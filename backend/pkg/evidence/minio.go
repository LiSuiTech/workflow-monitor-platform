package evidence

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type MinIOStore struct {
	cfg    Config
	client *http.Client
	region string
}

func NewMinIOStore(cfg Config) (*MinIOStore, error) {
	if !cfg.Ready() {
		return nil, fmt.Errorf("minio config incomplete")
	}
	endpoint := cfg.Endpoint
	if !strings.Contains(endpoint, "://") {
		scheme := "http"
		if cfg.UseSSL {
			scheme = "https"
		}
		endpoint = scheme + "://" + endpoint
	}
	cfg.Endpoint = strings.TrimRight(endpoint, "/")
	return &MinIOStore{cfg: cfg, client: &http.Client{Timeout: 30 * time.Second}, region: "us-east-1"}, nil
}

func NewStoreFromEnv() ObjectStore {
	cfg := ConfigFromEnv()
	if !cfg.Ready() {
		return NoopStore{}
	}
	store, err := NewMinIOStore(cfg)
	if err != nil {
		return NoopStore{}
	}
	return store
}

type NoopStore struct{}

func (NoopStore) Enabled() bool { return false }
func (NoopStore) Put(context.Context, string, string, []byte) error { return nil }
func (NoopStore) PresignGET(context.Context, string, time.Duration) (string, error) {
	return "", fmt.Errorf("evidence store is not configured")
}

func (s *MinIOStore) Enabled() bool { return true }

func (s *MinIOStore) Put(ctx context.Context, key, contentType string, data []byte) error {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	u, err := url.Parse(fmt.Sprintf("%s/%s/%s", s.cfg.Endpoint, s.cfg.Bucket, strings.TrimLeft(key, "/")))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Content-Length", fmt.Sprintf("%d", len(data)))
	if err := s.sign(req, data); err != nil {
		return err
	}
	res, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("minio put %s: status %d: %s", key, res.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func awsNL() string { return string([]byte{10}) }

func (s *MinIOStore) PresignGET(_ context.Context, key string, expiry time.Duration) (string, error) {
	if expiry <= 0 {
		expiry = time.Hour
	}
	if expiry > 7*24*time.Hour {
		expiry = 7 * 24 * time.Hour
	}
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	credential := fmt.Sprintf("%s/%s/%s/s3/aws4_request", s.cfg.AccessKey, dateStamp, s.region)
	host := strings.TrimPrefix(strings.TrimPrefix(s.cfg.Endpoint, "https://"), "http://")
	query := url.Values{}
	query.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	query.Set("X-Amz-Credential", credential)
	query.Set("X-Amz-Date", amzDate)
	query.Set("X-Amz-Expires", fmt.Sprintf("%d", int(expiry.Seconds())))
	query.Set("X-Amz-SignedHeaders", "host")
	canonicalURI := "/" + s.cfg.Bucket + "/" + strings.TrimLeft(key, "/")
	nl := awsNL()
	canonicalHeaders := "host:" + host + nl
	payloadHash := "UNSIGNED-PAYLOAD"
	canonicalRequest := strings.Join([]string{http.MethodGet, canonicalURI, query.Encode(), canonicalHeaders, "host", payloadHash}, nl)
	scope := dateStamp + "/" + s.region + "/s3/aws4_request"
	stringToSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, hashHex([]byte(canonicalRequest))}, nl)
	sig := hex.EncodeToString(signAWS(s.cfg.SecretKey, dateStamp, s.region, "s3", stringToSign))
	query.Set("X-Amz-Signature", sig)
	return fmt.Sprintf("%s%s?%s", s.cfg.Endpoint, canonicalURI, query.Encode()), nil
}

func (s *MinIOStore) sign(req *http.Request, payload []byte) error {
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := hashHex(payload)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	req.Header.Set("X-Amz-Date", amzDate)
	host := req.URL.Host
	nl := awsNL()
	canonicalHeaders := "content-type:" + req.Header.Get("Content-Type") + nl + "host:" + host + nl + "x-amz-content-sha256:" + payloadHash + nl + "x-amz-date:" + amzDate + nl
	signedHeaders := "content-type;host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := strings.Join([]string{req.Method, req.URL.EscapedPath(), "", canonicalHeaders, signedHeaders, payloadHash}, nl)
	scope := dateStamp + "/" + s.region + "/s3/aws4_request"
	stringToSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, hashHex([]byte(canonicalRequest))}, nl)
	sig := hex.EncodeToString(signAWS(s.cfg.SecretKey, dateStamp, s.region, "s3", stringToSign))
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s/%s/s3/aws4_request, SignedHeaders=%s, Signature=%s", s.cfg.AccessKey, dateStamp, s.region, signedHeaders, sig))
	return nil
}

func hashHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func signAWS(secret, dateStamp, region, service, stringToSign string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secret), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	kSigning := hmacSHA256(kService, "aws4_request")
	return hmacSHA256(kSigning, stringToSign)
}

func hmacSHA256(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte(data))
	return h.Sum(nil)
}

// Get 读取对象内容（用于后端代理告警抓拍图/视频，避免向前端暴露会过期的预签名地址）。
func (s *MinIOStore) Get(ctx context.Context, key string) ([]byte, string, error) {
	u, err := url.Parse(fmt.Sprintf("%s/%s/%s", s.cfg.Endpoint, s.cfg.Bucket, strings.TrimLeft(key, "/")))
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	if err := s.signGet(req); err != nil {
		return nil, "", err
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return nil, "", fmt.Errorf("minio get %s: status %d: %s", key, res.StatusCode, strings.TrimSpace(string(body)))
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 256<<20))
	if err != nil {
		return nil, "", err
	}
	ct := res.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/octet-stream"
	}
	return data, ct, nil
}

func (s *MinIOStore) signGet(req *http.Request) error {
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := hashHex(nil)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	req.Header.Set("X-Amz-Date", amzDate)
	host := req.URL.Host
	nl := awsNL()
	canonicalHeaders := "host:" + host + nl + "x-amz-content-sha256:" + payloadHash + nl + "x-amz-date:" + amzDate + nl
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := strings.Join([]string{req.Method, req.URL.EscapedPath(), "", canonicalHeaders, signedHeaders, payloadHash}, nl)
	scope := dateStamp + "/" + s.region + "/s3/aws4_request"
	stringToSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, hashHex([]byte(canonicalRequest))}, nl)
	sig := hex.EncodeToString(signAWS(s.cfg.SecretKey, dateStamp, s.region, "s3", stringToSign))
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s/%s/s3/aws4_request, SignedHeaders=%s, Signature=%s", s.cfg.AccessKey, dateStamp, s.region, signedHeaders, sig))
	return nil
}
