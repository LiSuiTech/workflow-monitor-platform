package service_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"workflow-monitor-platform/pkg/domain"
	"workflow-monitor-platform/pkg/storage"
	"workflow-monitor-platform/services/workflow-admin/internal/biz"
	"workflow-monitor-platform/services/workflow-admin/internal/server"
	"workflow-monitor-platform/services/workflow-admin/internal/service"
)

func TestPushTargetEndpoint(t *testing.T) {
	store, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	uc := biz.NewAdminUsecase(store)
	srv := server.NewHTTPServer(":0", service.NewAdminHTTP(uc))

	call := func(id, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/push-targets/"+id+"/test", strings.NewReader(body))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()

	cases := []struct {
		name        string
		status      int
		body        string
		wantMsg     string
		wantError   string
		unreachable bool
	}{
		{name: "success", status: 200, wantMsg: "Workflow 监控平台测试推送"},
		{name: "custom message", status: 200, body: `{"message":"自定义测试"}`, wantMsg: "自定义测试"},
		{name: "server error", status: 500, body: "{}", wantMsg: "Workflow 监控平台测试推送", wantError: "500"},
		{name: "unreachable", unreachable: true, wantMsg: "Workflow 监控平台测试推送", wantError: "连接被拒绝"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			received := make(chan map[string]any, 1)
			address := closedURL
			if !tc.unreachable {
				receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
						t.Errorf("unexpected request: %s %s", r.Method, r.Header.Get("Content-Type"))
					}
					var payload map[string]any
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Errorf("decode payload: %v", err)
					}
					select {
					case received <- payload:
					default:
					}
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(strings.Repeat("a", 3000)))
				}))
				defer receiver.Close()
				address = receiver.URL
			}
			target, err := uc.CreatePushTarget(context.Background(), &domain.PushTarget{Name: "测试推送地址", Address: address})
			if err != nil {
				t.Fatal(err)
			}
			rec := call(target.ID, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			var got biz.PushTestResult
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.OK != (tc.wantError == "") || got.StatusCode != tc.status {
				t.Fatalf("unexpected result: %+v", got)
			}
			if tc.wantError == "" && got.Error != "" {
				t.Errorf("unexpected error: %s", got.Error)
			}
			if tc.wantError != "" && !strings.Contains(got.Error, tc.wantError) {
				t.Errorf("error = %q, want containing %q", got.Error, tc.wantError)
			}
			if got.URL != address || got.LatencyMS < 0 {
				t.Errorf("unexpected url or latency: %+v", got)
			}
			payload := got.SentPayload
			if !tc.unreachable {
				payload = <-received
				if len(got.ResponsePreview) != 2048 {
					t.Errorf("preview length = %d", len(got.ResponsePreview))
				}
			}
			if payload["test"] != true || payload["message"] != tc.wantMsg || payload["target_id"] != target.ID {
				t.Errorf("unexpected payload: %+v", payload)
			}
		})
	}

	t.Run("not found", func(t *testing.T) {
		if rec := call("missing", ""); rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("invalid body", func(t *testing.T) {
		target, err := uc.CreatePushTarget(context.Background(), &domain.PushTarget{Name: "无效请求", Address: closedURL})
		if err != nil {
			t.Fatal(err)
		}
		if rec := call(target.ID, "{"); rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
	})
}
