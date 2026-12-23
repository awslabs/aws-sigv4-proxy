package handler

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go/aws/credentials"
	v4 "github.com/aws/aws-sdk-go/aws/signer/v4"
	"github.com/stretchr/testify/assert"
)

// Credentials and time from the AWS SigV4 test suite.
const (
	testAccessKey = "AKIDEXAMPLE"
	testSecretKey = "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"
)

var testSigningTime = time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)

// signedRequest is the part of the outgoing request that the signature determines.
type signedRequest struct {
	url           string
	host          string
	authorization string
	date          string
	contentSHA256 string
	securityToken string
}

// TestProxyClient_DoSignatures pins the exact signature of the proxied request
// for each signing path, so a change of signer implementation that alters any
// signature fails here.
func TestProxyClient_DoSignatures(t *testing.T) {
	defer func(orig func() time.Time) { now = orig }(now)
	now = func() time.Time { return testSigningTime }

	newRequest := func(method, host, target, body string) *http.Request {
		u, err := url.Parse(target)
		assert.NoError(t, err)
		req := &http.Request{Method: method, URL: u, Host: host, Header: http.Header{}}
		if body != "" {
			req.Body = io.NopCloser(strings.NewReader(body))
			req.ContentLength = int64(len(body))
		}
		return req
	}

	for _, tc := range []struct {
		name         string
		request      *http.Request
		token        string
		unsigned     bool
		signingName  string
		region       string
		signingHost  string
		hostOverride string
		want         signedRequest
	}{
		{
			// AWS SigV4 test suite: get-vanilla.
			name:        "aws test suite get-vanilla",
			request:     newRequest("GET", "example.amazonaws.com", "/", ""),
			signingName: "service",
			region:      "us-east-1",
			want: signedRequest{
				url:           "https://example.amazonaws.com/",
				host:          "example.amazonaws.com",
				authorization: "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31",
				date:          "20150830T123600Z",
			},
		},
		{
			// AWS SigV4 test suite: get-vanilla-query-order-key-case.
			name:        "aws test suite get-vanilla-query-order-key-case",
			request:     newRequest("GET", "example.amazonaws.com", "/?Param2=value2&Param1=value1", ""),
			signingName: "service",
			region:      "us-east-1",
			want: signedRequest{
				url:           "https://example.amazonaws.com/?Param1=value1&Param2=value2",
				host:          "example.amazonaws.com",
				authorization: "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=b97d918cfa904a5beff61c982a1b6f458b799221646efd99d3219ec94cdf2500",
				date:          "20150830T123600Z",
			},
		},
		{
			name:    "v4 GET with escaped path and query resolved from host",
			request: newRequest("GET", "search-domain.us-west-2.es.amazonaws.com", "/index/_doc/a:b%20c?q=a+b&size=10", ""),
			want: signedRequest{
				url:           "https://search-domain.us-west-2.es.amazonaws.com/index/_doc/a:b%20c?q=a%20b&size=10",
				host:          "search-domain.us-west-2.es.amazonaws.com",
				authorization: "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-west-2/es/aws4_request, SignedHeaders=host;x-amz-date, Signature=402f004cff4545877b0331cab604cb515f320437d53755636df6ac0bc21f6e3a",
				date:          "20150830T123600Z",
			},
		},
		{
			name:    "v4 POST with body to regional STS",
			request: newRequest("POST", "sts.eu-central-1.amazonaws.com", "/", "Action=GetCallerIdentity&Version=2011-06-15"),
			want: signedRequest{
				url:           "https://sts.eu-central-1.amazonaws.com/",
				host:          "sts.eu-central-1.amazonaws.com",
				authorization: "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/eu-central-1/sts/aws4_request, SignedHeaders=host;x-amz-date, Signature=1936ab80e43374dc7dda6c323fffc2388d341bd81d94c0d01461212b322f30f0",
				date:          "20150830T123600Z",
			},
		},
		{
			name:    "v4 POST with session token",
			request: newRequest("POST", "sts.eu-central-1.amazonaws.com", "/", "Action=GetCallerIdentity&Version=2011-06-15"),
			token:   "SESSIONTOKEN",
			want: signedRequest{
				url:           "https://sts.eu-central-1.amazonaws.com/",
				host:          "sts.eu-central-1.amazonaws.com",
				authorization: "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/eu-central-1/sts/aws4_request, SignedHeaders=host;x-amz-date;x-amz-security-token, Signature=b8e4dd4ce2d92c81c5dfcc7aa186ff186a636d9d84ad420068c75d973a93d68c",
				date:          "20150830T123600Z",
				securityToken: "SESSIONTOKEN",
			},
		},
		{
			name:    "s3v4 PUT with path that needs escaping",
			request: newRequest("PUT", "mybucket.s3.eu-central-1.amazonaws.com", "/2026-01-01T00:00:00%20file+x.json", "hello"),
			want: signedRequest{
				url:           "https://mybucket.s3.eu-central-1.amazonaws.com/2026-01-01T00%3A00%3A00%20file%2Bx.json",
				host:          "mybucket.s3.eu-central-1.amazonaws.com",
				authorization: "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/eu-central-1/s3/aws4_request, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=afac3fec52dbbe34ef8b360469f1e64d0236b1429e5c960f17f712563fca1a4e",
				date:          "20150830T123600Z",
				contentSHA256: "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824",
			},
		},
		{
			name:     "s3v4 PUT with unsigned payload",
			request:  newRequest("PUT", "mybucket.s3.eu-central-1.amazonaws.com", "/key.json", "hello"),
			unsigned: true,
			want: signedRequest{
				url:           "https://mybucket.s3.eu-central-1.amazonaws.com/key.json",
				host:          "mybucket.s3.eu-central-1.amazonaws.com",
				authorization: "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/eu-central-1/s3/aws4_request, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=2e7b57ace8ef429c7b22fd9aaaaad12d81c4b8b227ebb5222184827cbeb373a3",
				date:          "20150830T123600Z",
				contentSHA256: "UNSIGNED-PAYLOAD",
			},
		},
		{
			// v1 resolves older S3 regions (us-east-1, us-west-2, eu-west-1, ...) to the
			// "s3" signing method, which the proxy signs as a presigned URL.
			name:    "s3 signing method presigns the URL",
			request: newRequest("PUT", "mybucket.s3.us-west-2.amazonaws.com", "/2026-01-01T00:00:00%20file+x.json", "hello"),
			want: signedRequest{
				url:  "https://mybucket.s3.us-west-2.amazonaws.com/2026-01-01T00%3A00%3A00%20file%2Bx.json?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=AKIDEXAMPLE%2F20150830%2Fus-west-2%2Fs3%2Faws4_request&X-Amz-Date=20150830T123600Z&X-Amz-Expires=3600&X-Amz-SignedHeaders=host&X-Amz-Signature=4685cfe169dab6bedca8a8ff4ab7d47e285cb3e81a6fa0b50607582d5bfae815",
				host: "mybucket.s3.us-west-2.amazonaws.com",
			},
		},
		{
			name:         "signing host differs from upstream host",
			request:      newRequest("GET", "localhost:8080", "/_cluster/health", ""),
			signingName:  "es",
			region:       "eu-west-1",
			signingHost:  "eu-west-1.es.amazonaws.com",
			hostOverride: "localhost:4443",
			want: signedRequest{
				url:           "https://localhost:4443/_cluster/health",
				host:          "eu-west-1.es.amazonaws.com",
				authorization: "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/eu-west-1/es/aws4_request, SignedHeaders=host;x-amz-date, Signature=3fa71de8615261d6f7fdda4f85af175ef666f25439b9d47e6ab3740526fd642e",
				date:          "20150830T123600Z",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &mockHTTPClient{}
			p := &ProxyClient{
				Signer: v4.NewSigner(credentials.NewStaticCredentials(testAccessKey, testSecretKey, tc.token), func(s *v4.Signer) {
					s.UnsignedPayload = tc.unsigned
				}),
				Client:              client,
				SigningNameOverride: tc.signingName,
				RegionOverride:      tc.region,
				SigningHostOverride: tc.signingHost,
				HostOverride:        tc.hostOverride,
			}

			_, err := p.Do(tc.request)
			assert.NoError(t, err)

			got := client.Request
			assert.Equal(t, tc.want, signedRequest{
				url:           got.URL.String(),
				host:          got.Host,
				authorization: got.Header.Get("Authorization"),
				date:          got.Header.Get("X-Amz-Date"),
				contentSHA256: got.Header.Get("X-Amz-Content-Sha256"),
				securityToken: got.Header.Get("X-Amz-Security-Token"),
			})
		})
	}
}

func TestProxyClient_DoRejectsUnsupportedSigningMethod(t *testing.T) {
	p := &ProxyClient{
		Signer: v4.NewSigner(credentials.NewStaticCredentials(testAccessKey, testSecretKey, "")),
		Client: &mockHTTPClient{},
	}
	req := &http.Request{Method: "GET", URL: &url.URL{Path: "/"}, Host: "sdb.us-west-2.amazonaws.com", Header: http.Header{}}

	_, err := p.Do(req)

	assert.EqualError(t, err, "unable to sign with specified signing method v2 for service sdb")
}
