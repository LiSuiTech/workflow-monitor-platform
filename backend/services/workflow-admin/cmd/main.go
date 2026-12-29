package main

import (
	"flag"
	"os"

	"github.com/go-kratos/kratos/v2"
	"github.com/go-kratos/kratos/v2/log"

	"workflow-monitor-platform/services/workflow-admin/internal/biz"
	"workflow-monitor-platform/services/workflow-admin/internal/conf"
	"workflow-monitor-platform/services/workflow-admin/internal/data"
	"workflow-monitor-platform/services/workflow-admin/internal/server"
	"workflow-monitor-platform/services/workflow-admin/internal/service"
)

var (
	Name    = "workflow-admin"
	Version = "0.2.0"
)

func main() {
	addr := flag.String("addr", env("ADMIN_HTTP_ADDR", ":8081"), "http listen address")
	dataDir := flag.String("data-dir", env("ADMIN_DATA_DIR", "./data/admin-store"), "local store directory")
	driver := flag.String("driver", env("ADMIN_DATA_DRIVER", "local"), "data driver: local|postgres")
	dsn := flag.String("postgres-dsn", env("POSTGRES_DSN", "postgres://workflow:workflow@127.0.0.1:5432/workflow?sslmode=disable"), "postgres dsn")
	flag.Parse()

	logger := log.With(log.NewStdLogger(os.Stdout),
		"ts", log.DefaultTimestamp,
		"caller", log.DefaultCaller,
		"service", Name,
		"version", Version,
	)
	helper := log.NewHelper(logger)

	store, err := data.NewStore(conf.Data{
		Driver:      *driver,
		LocalDir:    *dataDir,
		PostgresDSN: *dsn,
	})
	if err != nil {
		helper.Fatalf("init store: %v", err)
	}
	uc := biz.NewAdminUsecase(store)
	runtimeURL := env("RUNTIME_BASE_URL", "http://workflow-runtime:8082")
	uc.SetPublishedWorkflowNotifier(biz.NewRuntimePublishNotifier(runtimeURL))
	adminHTTP := service.NewAdminHTTP(uc)
	adminHTTP.StartDashboardSampler()
	httpSrv := server.NewHTTPServer(*addr, adminHTTP)

	app := kratos.New(
		kratos.Name(Name),
		kratos.Version(Version),
		kratos.Logger(logger),
		kratos.Server(httpSrv),
	)
	helper.Infof("workflow-admin listening on %s driver=%s", *addr, *driver)
	if err := app.Run(); err != nil {
		helper.Fatalf("run: %v", err)
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
