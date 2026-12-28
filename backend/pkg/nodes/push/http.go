package push

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type EndpointPolicy struct {
	AllowedHosts []string
	AllowHTTP    bool
	AllowPrivate bool
}

type HTTPSender struct {
	Client *http.Client
	Policy EndpointPolicy
}

func (s *HTTPSender) Send(ctx context.Context, delivery Delivery) error {
	if err := s.validateEndpoint(delivery.Endpoint); err != nil {
		return &PermanentError{Err: err}
	}
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, delivery.Endpoint, bytes.NewReader(delivery.Payload))
	if err != nil {
		return &PermanentError{Err: err}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", delivery.ID)
	request.Header.Set("User-Agent", "workflow-monitor-dispatcher/1")
	for key, value := range delivery.Headers {
		if strings.EqualFold(key, "Host") || strings.EqualFold(key, "Content-Length") {
			continue
		}
		request.Header.Set(key, value)
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64*1024))
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}
	err = fmt.Errorf("third-party endpoint returned %s", response.Status)
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
		return err
	}
	return &PermanentError{Err: err}
}

func (s *HTTPSender) validateEndpoint(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return fmt.Errorf("invalid delivery endpoint")
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && s.Policy.AllowHTTP) {
		return fmt.Errorf("endpoint scheme %q is not allowed", parsed.Scheme)
	}
	if len(s.Policy.AllowedHosts) > 0 {
		allowed := false
		for _, host := range s.Policy.AllowedHosts {
			if strings.EqualFold(parsed.Hostname(), host) {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("endpoint host %q is not allowlisted", parsed.Hostname())
		}
	}
	if !s.Policy.AllowPrivate {
		addresses, err := net.LookupIP(parsed.Hostname())
		if err != nil {
			return fmt.Errorf("resolve endpoint: %w", err)
		}
		for _, address := range addresses {
			if address.IsLoopback() || address.IsPrivate() || address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() {
				return fmt.Errorf("private endpoint address is not allowed")
			}
		}
	}
	return nil
}
