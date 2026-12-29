package biz

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// RuntimePublishNotifier asks workflow-runtime to load a newly published
// workflow into the running instances of that workflow.
type RuntimePublishNotifier struct {
	BaseURL string
	Client  *http.Client
}

func NewRuntimePublishNotifier(baseURL string) *RuntimePublishNotifier {
	return &RuntimePublishNotifier{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Client:  &http.Client{Timeout: 8 * time.Second},
	}
}

func (n *RuntimePublishNotifier) NotifyWorkflowPublished(ctx context.Context, workflowID string) error {
	if n == nil || n.BaseURL == "" || workflowID == "" {
		return nil
	}
	endpoint := n.BaseURL + "/api/v1/workflows/" + url.PathEscape(workflowID) + "/apply-published"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return err
	}
	client := n.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("apply published workflow: status %d", resp.StatusCode)
	}
	return nil
}
