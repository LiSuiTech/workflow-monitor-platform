package main

import (
	"context"
	"database/sql"
	"flag"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v2"
	"github.com/go-kratos/kratos/v2/log"
	_ "github.com/lib/pq"

	"workflow-monitor-platform/pkg/adapters/kimi"
	"workflow-monitor-platform/pkg/evidence"
	"workflow-monitor-platform/pkg/engine"
	"workflow-monitor-platform/pkg/inference"
	"workflow-monitor-platform/pkg/nodes/push"
	"workflow-monitor-platform/services/workflow-runtime/internal/biz"
	"workflow-monitor-platform/services/workflow-runtime/internal/conf"
	"workflow-monitor-platform/services/workflow-runtime/internal/data"
	"workflow-monitor-platform/services/workflow-runtime/internal/server"
	"workflow-monitor-platform/services/workflow-runtime/internal/service"
)

var (
	Name    = "workflow-runtime"
	Version = "0.3.0"
)

func main() {
	addr := flag.String("addr", env("RUNTIME_HTTP_ADDR", ":8082"), "http listen address")
	dataDir := flag.String("data-dir", env("RUNTIME_DATA_DIR", "./data/admin-store"), "local store directory")
	driver := flag.String("driver", env("RUNTIME_DATA_DRIVER", "local"), "data driver: local|postgres")
	dsn := flag.String("postgres-dsn", env("POSTGRES_DSN", "postgres://workflow:workflow@127.0.0.1:5432/workflow?sslmode=disable"), "postgres dsn")
	stateDriver := flag.String("runtime-state", env("RUNTIME_STATE", "memory"), "runtime state: memory|redis")
	redisAddr := flag.String("redis-addr", env("REDIS_ADDR", "127.0.0.1:6379"), "redis address")
	inferenceAddr := flag.String("inference-addr", env("INFERENCE_GRPC_ADDRESS", "127.0.0.1:50051"), "inference gRPC address")
	annotatedTemplate := flag.String("annotated-output", env("ANNOTATED_STREAM_URL_TEMPLATE", ""), "annotated RTMP output template containing {stream_id}")
	flag.Parse()

	logger := log.With(log.NewStdLogger(os.Stdout),
		"ts", log.DefaultTimestamp,
		"caller", log.DefaultCaller,
		"service", Name,
		"version", Version,
	)
	helper := log.NewHelper(logger)

	store, err := data.NewStore(conf.Data{Driver: *driver, LocalDir: *dataDir, PostgresDSN: *dsn})
	if err != nil {
		helper.Fatalf("init store: %v", err)
	}
	state, err := data.NewRuntimeState(conf.Data{RuntimeState: *stateDriver, RedisAddr: *redisAddr})
	if err != nil {
		helper.Fatalf("init runtime state: %v", err)
	}

	adapters := biz.RuntimeAdapters{}
	var decoder *kimi.FFmpegVideoDecoder
	var annotator *kimi.MergeAnnotator
	var inferenceClient *inference.Client
	if *inferenceAddr != "" {
		decoder = kimi.NewFFmpegVideoDecoder()
		inferenceClient, err = inference.Dial(*inferenceAddr)
		if err != nil {
			helper.Fatalf("dial inference: %v", err)
		}
		adapters.Decoder = decoder
		adapters.Inference = &kimi.GRPCInferService{Client: inferenceClient}
		helper.Warn("inference gRPC uses plaintext transport; deploy only on a trusted private network")
	}
	annotator = kimi.NewMergeAnnotator(func(streamID string) string {
		if strings.Contains(streamID, "://") {
			return streamID
		}
		if *annotatedTemplate == "" {
			return ""
		}
		return strings.ReplaceAll(*annotatedTemplate, "{stream_id}", streamID)
	}, 15)
	adapters.Annotator = annotator
	if *annotatedTemplate == "" {
		helper.Warn("ANNOTATED_STREAM_URL_TEMPLATE is empty; annotated live stream can still use a full output URL on the 标注直播流 node, but no media server is configured by default")
	}

	var deliveryDB *sql.DB
	var deliveryStore push.Store
	if *driver == "postgres" {
		deliveryDB, err = sql.Open("postgres", *dsn)
		if err != nil {
			helper.Fatalf("open delivery store: %v", err)
		}
		deliveryStore = &push.PostgresStore{DB: deliveryDB}
	} else {
		deliveryStore = push.NewMemoryStore()
	}
	dispatcher := &push.Dispatcher{
		Store: deliveryStore,
		Sender: &push.HTTPSender{Policy: push.EndpointPolicy{
			AllowedHosts: splitCSV(os.Getenv("PUSH_ALLOWED_HOSTS")),
			AllowHTTP:    envBool("PUSH_ALLOW_HTTP", false), AllowPrivate: envBool("PUSH_ALLOW_PRIVATE", false),
		}},
		PollInterval: 250 * time.Millisecond,
	}
	adapters.Pusher = &kimi.DataPusher{Dispatcher: dispatcher}
	adapters.Evidence = evidence.NewAttacher(evidence.NewStoreFromEnv(), evidence.NewRingBuffer())
	adapters.ServerCollector = &kimi.ServerCollector{Devices: store, Settings: store}
	adapters.FaultCorrelator = &kimi.FaultCorrelator{}
	adapters.OnError = func(err error) { helper.Error(err) }

	engine.SetModelResolver(biz.NewModelResolver(store))
	uc := biz.NewRuntimeUsecase(store, state)
	if err := uc.SetAdapters(adapters); err != nil {
		helper.Fatalf("configure runtime adapters: %v", err)
	}
	if err := uc.StopInstancesUsingDisabledDevices(context.Background()); err != nil {
		helper.Errorf("stop instances on disabled devices: %v", err)
	}
	if err := uc.ResumeRunningInstances(context.Background()); err != nil {
		helper.Errorf("resume running instances: %v", err)
	}
	go uc.WatchPublishedWorkflows(context.Background(), 2*time.Second)
	pushCtx, stopPush := context.WithCancel(context.Background())
	go func() {
		if err := dispatcher.Run(pushCtx); err != nil && err != context.Canceled {
			helper.Errorf("push dispatcher stopped: %v", err)
		}
	}()
	defer func() {
		stopPush()
		uc.Close()
		if annotator != nil {
			_ = annotator.Close()
		}
		if decoder != nil {
			_ = decoder.Close()
		}
		if inferenceClient != nil {
			_ = inferenceClient.Close()
		}
		if deliveryDB != nil {
			_ = deliveryDB.Close()
		}
	}()

	httpSrv := server.NewHTTPServer(*addr, service.NewRuntimeHTTP(uc))
	app := kratos.New(kratos.Name(Name), kratos.Version(Version), kratos.Logger(logger), kratos.Server(httpSrv))
	helper.Infof("workflow-runtime listening on %s driver=%s state=%s inference=%s", *addr, *driver, *stateDriver, *inferenceAddr)
	if err := app.Run(); err != nil {
		helper.Fatalf("run: %v", err)
	}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func splitCSV(value string) []string {
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
