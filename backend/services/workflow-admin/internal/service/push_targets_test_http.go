package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	khttp "github.com/go-kratos/kratos/v2/transport/http"
)

type originalRequestContextKey struct{}

// PreserveRequestContext 保存原始请求上下文，使测试推送不受 Kratos 默认 1 秒超时影响，
// 同时在客户端断开时仍能取消请求。
func PreserveRequestContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), originalRequestContextKey{}, r.Context())
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (h *AdminHTTP) testPushTarget(ctx khttp.Context) error {
	id := pathID(ctx)
	target, err := h.uc.GetPushTarget(ctx, id)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "not found") || strings.Contains(msg, "invalid input syntax for type uuid") {
			return writeErr(ctx, http.StatusNotFound, fmt.Errorf("推送地址不存在或已删除：%s", id))
		}
		return writeErr(ctx, http.StatusInternalServerError, err)
	}
	if target == nil {
		return writeErr(ctx, http.StatusNotFound, fmt.Errorf("推送地址不存在或已删除：%s", id))
	}

	var in struct {
		Message string `json:"message"`
	}
	req := ctx.Request()
	if req.Body != nil {
		defer req.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(req.Body, 64*1024+1))
		if err != nil {
			return writeErr(ctx, http.StatusBadRequest, fmt.Errorf("读取请求内容失败：%w", err))
		}
		if len(raw) > 64*1024 {
			return writeErr(ctx, http.StatusBadRequest, errors.New("请求内容过大"))
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &in); err != nil {
				return writeErr(ctx, http.StatusBadRequest, fmt.Errorf("请求内容格式错误，应为 JSON 对象，message 为字符串：%w", err))
			}
		}
	}

	sendCtx := ctx.Request().Context()
	if original, ok := sendCtx.Value(originalRequestContextKey{}).(context.Context); ok {
		sendCtx = original
	}
	result, err := h.uc.TestPushTarget(sendCtx, id, in.Message)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return writeErr(ctx, http.StatusNotFound, fmt.Errorf("推送地址不存在或已删除：%s", id))
		}
		return writeErr(ctx, http.StatusInternalServerError, err)
	}
	return ctx.JSON(http.StatusOK, result)
}
