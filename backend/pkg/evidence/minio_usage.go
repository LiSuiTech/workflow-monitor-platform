package evidence

import (
	"context"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// BucketUsage 统计桶内对象数量与总字节数（S3 ListObjectsV2，只读），用于数据看板的告警证据容量。
func (s *MinIOStore) BucketUsage(ctx context.Context) (objects int64, bytes int64, err error) {
	token := ""
	for page := 0; page < 1000; page++ {
		q := url.Values{}
		q.Set("list-type", "2")
		q.Set("max-keys", "1000")
		if token != "" {
			q.Set("continuation-token", token)
		}
		u := fmt.Sprintf("%s/%s?%s", s.cfg.Endpoint, s.cfg.Bucket, q.Encode())
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return 0, 0, err
		}
		s.signGetQuery(req)
		res, err := s.client.Do(req)
		if err != nil {
			return 0, 0, err
		}
		body, rerr := io.ReadAll(io.LimitReader(res.Body, 32<<20))
		res.Body.Close()
		if rerr != nil {
			return 0, 0, rerr
		}
		if res.StatusCode/100 != 2 {
			msg := string(body)
			if len(msg) > 512 {
				msg = msg[:512]
			}
			return 0, 0, fmt.Errorf("minio list: status %d: %s", res.StatusCode, strings.TrimSpace(msg))
		}
		var lr struct {
			IsTruncated           bool   `xml:"IsTruncated"`
			NextContinuationToken string `xml:"NextContinuationToken"`
			Contents              []struct {
				Size int64 `xml:"Size"`
			} `xml:"Contents"`
		}
		if err := xml.Unmarshal(body, &lr); err != nil {
			return 0, 0, err
		}
		for _, c := range lr.Contents {
			objects++
			bytes += c.Size
		}
		if !lr.IsTruncated || lr.NextContinuationToken == "" {
			return objects, bytes, nil
		}
		token = lr.NextContinuationToken
	}
	return objects, bytes, nil
}

// Bucket 返回配置的桶名。
func (s *MinIOStore) Bucket() string { return s.cfg.Bucket }

// signGetQuery 与 signGet 相同，但把规范化后的查询串纳入签名（ListObjectsV2 需要）。
func (s *MinIOStore) signGetQuery(req *http.Request) {
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := hashHex(nil)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	req.Header.Set("X-Amz-Date", amzDate)
	host := req.URL.Host
	nl := awsNL()
	canonicalQuery := strings.ReplaceAll(req.URL.Query().Encode(), "+", "%20")
	canonicalHeaders := "host:" + host + nl + "x-amz-content-sha256:" + payloadHash + nl + "x-amz-date:" + amzDate + nl
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := strings.Join([]string{req.Method, req.URL.EscapedPath(), canonicalQuery, canonicalHeaders, signedHeaders, payloadHash}, nl)
	scope := dateStamp + "/" + s.region + "/s3/aws4_request"
	stringToSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, hashHex([]byte(canonicalRequest))}, nl)
	sig := hex.EncodeToString(signAWS(s.cfg.SecretKey, dateStamp, s.region, "s3", stringToSign))
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s/%s/s3/aws4_request, SignedHeaders=%s, Signature=%s", s.cfg.AccessKey, dateStamp, s.region, signedHeaders, sig))
}
