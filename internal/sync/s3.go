package syncengine

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// S3Config configures an S3-compatible RemoteStore (Cloudflare R2, MinIO, AWS S3, Aliyun OSS, etc.).
type S3Config struct {
	Endpoint        string // e.g. "https://<account>.r2.cloudflarestorage.com"
	Region          string // e.g. "auto" (Cloudflare R2) or "us-east-1"
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	Prefix          string // optional key prefix inside the bucket, e.g. "mora"
}

// S3Remote implements RemoteStore using pure-Go AWS Signature Version 4 (zero external SDK bloat).
type S3Remote struct {
	endpoint        *url.URL
	region          string
	bucket          string
	accessKeyID     string
	secretAccessKey string
	prefix          string
	client          *http.Client
	nowFn           func() time.Time
}

// NewS3Remote validates cfg and creates a path-style S3/R2 RemoteStore.
func NewS3Remote(cfg S3Config) (*S3Remote, error) {
	raw := strings.TrimSpace(cfg.Endpoint)
	if raw == "" {
		return nil, fmt.Errorf("s3 endpoint is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid s3 endpoint %q", raw)
	}
	bucket := strings.Trim(strings.TrimSpace(cfg.Bucket), "/")
	if bucket == "" {
		return nil, fmt.Errorf("s3 bucket is required")
	}
	if strings.TrimSpace(cfg.AccessKeyID) == "" || strings.TrimSpace(cfg.SecretAccessKey) == "" {
		return nil, fmt.Errorf("s3 access key and secret key are required")
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "auto"
	}
	prefix := strings.Trim(strings.TrimSpace(cfg.Prefix), "/")
	if prefix != "" {
		prefix += "/"
	}

	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""

	return &S3Remote{
		endpoint:        u,
		region:          region,
		bucket:          bucket,
		accessKeyID:     strings.TrimSpace(cfg.AccessKeyID),
		secretAccessKey: strings.TrimSpace(cfg.SecretAccessKey),
		prefix:          prefix,
		client:          &http.Client{Timeout: 30 * time.Second},
		nowFn:           func() time.Time { return time.Now().UTC() },
	}, nil
}

func (s *S3Remote) fullKey(key string) string {
	return s.prefix + strings.TrimLeft(key, "/")
}

func (s *S3Remote) trimPrefix(full string) string {
	return strings.TrimPrefix(full, s.prefix)
}

func (s *S3Remote) buildURL(objectKey string, query url.Values) (*url.URL, string) {
	u := *s.endpoint
	var segs []string
	if base := strings.Trim(u.Path, "/"); base != "" {
		segs = append(segs, strings.Split(base, "/")...)
	}
	segs = append(segs, s.bucket)
	if objectKey != "" {
		segs = append(segs, strings.Split(strings.TrimLeft(objectKey, "/"), "/")...)
	}
	encSegs := make([]string, len(segs))
	for i, seg := range segs {
		encSegs[i] = awsURIEncode(seg)
	}
	canonPath := "/" + strings.Join(encSegs, "/")
	u.Path = "/" + strings.Join(segs, "/")
	u.RawPath = canonPath
	if len(query) > 0 {
		u.RawQuery = canonicalQueryString(query)
	}
	return &u, canonPath
}

func (s *S3Remote) doSigned(ctx context.Context, method, objectKey string, query url.Values, body []byte, contentType string) (*http.Response, error) {
	targetURL, canonPath := s.buildURL(objectKey, query)
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL.String(), bodyReader)
	if err != nil {
		return nil, err
	}
	now := s.nowFn().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := sha256Hex(body)

	req.Header.Set("Host", targetURL.Host)
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	// Build canonical headers (sorted lowercase)
	signedHeaderKeys := []string{"host", "x-amz-content-sha256", "x-amz-date"}
	var canonHeaders strings.Builder
	canonHeaders.WriteString("host:" + targetURL.Host + "\n")
	canonHeaders.WriteString("x-amz-content-sha256:" + payloadHash + "\n")
	canonHeaders.WriteString("x-amz-date:" + amzDate + "\n")
	signedHeaders := strings.Join(signedHeaderKeys, ";")

	canonQuery := canonicalQueryString(query)
	canonReq := strings.Join([]string{
		method,
		canonPath,
		canonQuery,
		canonHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, s.region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256Hex([]byte(canonReq)),
	}, "\n")

	signingKey := awsV4SigningKey(s.secretAccessKey, dateStamp, s.region, "s3")
	sig := hex.EncodeToString(hmacSHA256(signingKey, []byte(stringToSign)))
	authHeader := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.accessKeyID, scope, signedHeaders, sig)
	req.Header.Set("Authorization", authHeader)

	return s.client.Do(req)
}

type listBucketResult struct {
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
	Contents              []struct {
		Key          string `xml:"Key"`
		Size         int64  `xml:"Size"`
		LastModified string `xml:"LastModified"`
	} `xml:"Contents"`
}

func (s *S3Remote) List(ctx context.Context, prefix string) ([]RemoteObject, error) {
	fullPref := s.fullKey(prefix)
	var out []RemoteObject
	token := ""

	for {
		q := url.Values{}
		q.Set("list-type", "2")
		if fullPref != "" {
			q.Set("prefix", fullPref)
		}
		if token != "" {
			q.Set("continuation-token", token)
		}
		resp, err := s.doSigned(ctx, http.MethodGet, "", q, nil, "")
		if err != nil {
			return nil, err
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
		resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("s3 ListObjectsV2 returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		var parsed listBucketResult
		if err := xml.Unmarshal(raw, &parsed); err != nil {
			return nil, fmt.Errorf("parse s3 ListObjectsV2 XML: %w", err)
		}
		for _, item := range parsed.Contents {
			rel := s.trimPrefix(item.Key)
			if rel == "" || strings.HasSuffix(rel, "/") {
				continue
			}
			var mod time.Time
			if item.LastModified != "" {
				mod, _ = time.Parse(time.RFC3339, item.LastModified)
			}
			out = append(out, RemoteObject{
				Key:          rel,
				Size:         item.Size,
				LastModified: mod,
			})
		}
		if !parsed.IsTruncated || parsed.NextContinuationToken == "" {
			break
		}
		token = parsed.NextContinuationToken
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (s *S3Remote) Get(ctx context.Context, key string) ([]byte, error) {
	resp, err := s.doSigned(ctx, http.MethodGet, s.fullKey(key), nil, nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("s3 GetObject %q returned HTTP %d: %s", key, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return io.ReadAll(resp.Body)
}

func (s *S3Remote) Put(ctx context.Context, key string, data []byte) error {
	resp, err := s.doSigned(ctx, http.MethodPut, s.fullKey(key), nil, data, "application/octet-stream")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("s3 PutObject %q returned HTTP %d: %s", key, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

func (s *S3Remote) Delete(ctx context.Context, key string) error {
	resp, err := s.doSigned(ctx, http.MethodDelete, s.fullKey(key), nil, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("s3 DeleteObject %q returned HTTP %d: %s", key, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

func awsV4SigningKey(secret, dateStamp, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secret), []byte(dateStamp))
	kRegion := hmacSHA256(kDate, []byte(region))
	kService := hmacSHA256(kRegion, []byte(service))
	return hmacSHA256(kService, []byte("aws4_request"))
}

func hmacSHA256(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func canonicalQueryString(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		ek := awsURIEncode(k)
		for _, v := range vals {
			parts = append(parts, ek+"="+awsURIEncode(v))
		}
	}
	return strings.Join(parts, "&")
}

// awsURIEncode encodes s according to AWS SigV4 RFC 3986 rules (unreserved: A-Z a-z 0-9 - _ . ~).
func awsURIEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
