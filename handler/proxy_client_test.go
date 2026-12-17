/*
 * Copyright 2020 Amazon.com, Inc. or its affiliates. All Rights Reserved.
 *
 * Licensed under the Apache License, Version 2.0 (the "License").
 * You may not use this file except in compliance with the License.
 * A copy of the License is located at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * or in the "license" file accompanying this file. This file is distributed
 * on an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either
 * express or implied. See the License for the specific language governing
 * permissions and limitations under the License.
 */

package handler

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/endpoints"
	v4 "github.com/aws/aws-sdk-go/aws/signer/v4"
	"github.com/aws/aws-sdk-go/private/protocol/rest"
)

type mockHTTPClient struct {
	Client
	Request *http.Request
	Fail    bool
}

func (m *mockHTTPClient) Do(req *http.Request) (*http.Response, error) {
	if m.Fail {
		return nil, fmt.Errorf("mockHTTPClient.Do failed")
	}
	m.Request = req
	return &http.Response{}, nil
}

type mockProvider struct {
	credentials.Provider
	Fail bool
}

func (m *mockProvider) Retrieve() (credentials.Value, error) {
	if m.Fail {
		return credentials.Value{}, fmt.Errorf("mockProvider.Retrieve failed")
	}
	return credentials.Value{}, nil
}

func TestProxyClient_Do(t *testing.T) {
	type want struct {
		resp    *http.Response
		request *http.Request
		err     error
	}

	tests := []struct {
		name        string
		request     *http.Request
		proxyClient *ProxyClient
		want        *want
	}{
		{
			name: "should fail if unable to build new request",
			request: &http.Request{
				Method: "💩💩💩💩💩",
				URL:    &url.URL{},
				Host:   "execute-api.us-west-2.amazonaws.com",
				Body:   nil,
			},
			proxyClient: &ProxyClient{
				Client: &mockHTTPClient{},
			},
			want: &want{
				resp: nil,
				err:  fmt.Errorf(`net/http: invalid method "💩💩💩💩💩"`),
			},
		},
		{
			name: "should fail if unable to determine service name",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "badservice.host",
				Body:   nil,
			},
			proxyClient: &ProxyClient{
				Signer: v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				Client: &mockHTTPClient{},
			},
			want: &want{
				resp: nil,
				err:  fmt.Errorf(`unable to determine service from host: badservice.host`),
			},
		},
		{
			name: "should use SignNameOverride and RegionOverride if provided",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "badservice.host",
				Body:   nil,
			},
			proxyClient: &ProxyClient{
				Signer:              v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				Client:              &mockHTTPClient{},
				SigningNameOverride: "ec2",
				RegionOverride:      "us-west-2",
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "badservice.host",
				},
			},
		},
		{
			name: "should use HostOverride if provided",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "badservice.host",
				Body:   nil,
			},
			proxyClient: &ProxyClient{
				Signer:              v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				Client:              &mockHTTPClient{},
				SigningNameOverride: "ec2",
				RegionOverride:      "us-west-2",
				HostOverride:        "host.override",
			},
			want: &want{
				resp:    &http.Response{},
				request: &http.Request{Host: "host.override"},
				err:     nil,
			},
		},
		{
			name: "should fail if unable to sign request",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "execute-api.us-west-2.amazonaws.com",
				Body:   nil,
			},
			proxyClient: &ProxyClient{
				Signer: v4.NewSigner(credentials.NewCredentials(&mockProvider{
					Fail: true,
				})),
				Client: &mockHTTPClient{},
			},
			want: &want{
				resp: nil,
				err:  fmt.Errorf(`mockProvider.Retrieve failed`),
			},
		},
		{
			name: "should fail if unable to sign request",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "execute-api.us-west-2.amazonaws.com",
				Body:   nil,
			},
			proxyClient: &ProxyClient{
				Signer: v4.NewSigner(credentials.NewCredentials(&mockProvider{
					Fail: true,
				})),
				Client: &mockHTTPClient{},
			},
			want: &want{
				resp:    nil,
				request: nil,
				err:     fmt.Errorf(`mockProvider.Retrieve failed`),
			},
		},
		{
			name: "should fail if request to target host fails",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "execute-api.us-west-2.amazonaws.com",
				Body:   nil,
			},
			proxyClient: &ProxyClient{
				Signer: v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				Client: &mockHTTPClient{
					Fail: true,
				},
			},
			want: &want{
				resp: nil,
				err:  fmt.Errorf(`mockHTTPClient.Do failed`),
			},
		},
		{
			name: "should return request when everything 👍 (presign codepath)",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "s3.amazonaws.com",
				Body:   nil,
			},
			proxyClient: &ProxyClient{
				Signer: v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				Client: &mockHTTPClient{},
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "s3.amazonaws.com",
				},
			},
		},
		{
			name: "should return request when everything 👍",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "execute-api.us-west-2.amazonaws.com",
				Body:   nil,
			},
			proxyClient: &ProxyClient{
				Signer: v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				Client: &mockHTTPClient{},
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "execute-api.us-west-2.amazonaws.com",
				},
			},
		},
		{
			name: "should return request when everything 👍 for lambda function url",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "abcdefghijklmnopqrstuvwxyz123456.lambda-url.us-east-2.on.aws",
				Body:   nil,
			},
			proxyClient: &ProxyClient{
				Signer: v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				Client: &mockHTTPClient{},
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "abcdefghijklmnopqrstuvwxyz123456.lambda-url.us-east-2.on.aws",
				},
			},
		},
		{
			name: "should propagate non-zero content length",
			request: &http.Request{
				Method:        "PUT",
				URL:           &url.URL{},
				Host:          "not.important.host",
				ContentLength: 5,
				Body:          io.NopCloser(strings.NewReader("hello")),
			},
			proxyClient: &ProxyClient{
				Signer:              v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				SigningNameOverride: "ec2",
				RegionOverride:      "us-west-2",
				Client:              &mockHTTPClient{},
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "not.important.host",
				},
			},
		},
		{
			name: "should propagate content length when it's zero",
			request: &http.Request{
				Method:        "PUT",
				URL:           &url.URL{},
				Host:          "not.important.host",
				ContentLength: 0,
				Body:          io.NopCloser(strings.NewReader("")),
			},
			proxyClient: &ProxyClient{
				Signer:              v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				SigningNameOverride: "ec2",
				RegionOverride:      "us-west-2",
				Client:              &mockHTTPClient{},
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "not.important.host",
				},
			},
		},
		{
			name: "should not drop body for chunked requests",
			request: &http.Request{
				Method:           "POST",
				URL:              &url.URL{},
				Host:             "not.important.host",
				TransferEncoding: []string{"chunked"},
				Body:             io.NopCloser(strings.NewReader("5\r\nhello\r\n")),
			},
			proxyClient: &ProxyClient{
				Signer:              v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				SigningNameOverride: "ec2",
				RegionOverride:      "us-west-2",
				Client:              &mockHTTPClient{},
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "not.important.host",
					// The test callback func will check that new body is at
					// least as large as the original body.
				},
			},
		},
		{
			name: "should ignore content length for chunked requests",
			request: &http.Request{
				Method:           "POST",
				URL:              &url.URL{},
				Host:             "not.important.host",
				TransferEncoding: []string{"chunked"},
				ContentLength:    10000, // invalid, but should be ignored
				Body:             io.NopCloser(strings.NewReader("5\r\nhello\r\n0\r\n\r\n")),
			},
			proxyClient: &ProxyClient{
				Signer:              v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				SigningNameOverride: "ec2",
				RegionOverride:      "us-west-2",
				Client:              &mockHTTPClient{},
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "not.important.host",
					// The test callback func will check that new body is at
					// least as large as the original body.
				},
			},
		},
		{
			name: "should propagate nested unknown transfer encodings",
			request: &http.Request{
				Method:           "POST",
				URL:              &url.URL{},
				Host:             "not.important.host",
				TransferEncoding: []string{"chunked", "unregisteredBogus"},
				ContentLength:    0,
				Body:             io.NopCloser(strings.NewReader("5\r\nHELLO\r\n0\r\n\r\n")),
			},
			proxyClient: &ProxyClient{
				Signer:              v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				SigningNameOverride: "ec2",
				RegionOverride:      "us-west-2",
				Client:              &mockHTTPClient{},
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "not.important.host",
					// The test callback func will check that new body is at
					// least as large as the original body.
				},
			},
		},
		{
			name: "should duplicate specified headers with prefix",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "execute-api.us-west-2.amazonaws.com",
				Header: http.Header{
					"Authorization": []string{"customValue"},
					"User-Agent":    []string{"customAgent"},
				},
				Body: nil,
			},
			proxyClient: &ProxyClient{
				Signer:                  v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				Client:                  &mockHTTPClient{},
				DuplicateRequestHeaders: []string{"Authorization"},
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "execute-api.us-west-2.amazonaws.com",
					Header: http.Header{
						"X-Original-Authorization": []string{"customValue"},
						"User-Agent":               []string{"customAgent"},
					},
				},
			},
		},
		{
			name: "should not duplicate empty headers with prefix",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "execute-api.us-west-2.amazonaws.com",
				Body:   nil,
			},
			proxyClient: &ProxyClient{
				Signer:                  v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				Client:                  &mockHTTPClient{},
				DuplicateRequestHeaders: []string{"NonExistentHeader"},
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "execute-api.us-west-2.amazonaws.com",
					Header: http.Header{
						// Ensure headers are not present
						"X-Original-NonExistentHeader": nil,
					},
				},
			},
		},
		{
			name: "should add the custom header",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "execute-api.us-west-2.amazonaws.com",
				Body:   nil,
				Header: http.Header{
					"User-Agent": []string{"customAgent"},
				},
			},
			proxyClient: &ProxyClient{
				Signer:                  v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				Client:                  &mockHTTPClient{},
				DuplicateRequestHeaders: []string{"NonExistentHeader"},
				CustomHeaders:           http.Header{"Custom-Header": []string{"customValue"}},
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "execute-api.us-west-2.amazonaws.com",
					Header: http.Header{
						"User-Agent": []string{"customAgent"},
						//Ensure the custom header is present
						"Custom-Header": []string{"customValue"},
					},
				},
			},
		},
		{
			name: "should not overwrite origin header with a custom header",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "execute-api.us-west-2.amazonaws.com",
				Header: http.Header{
					"Custom-Header": []string{"customValue"},
					"User-Agent":    []string{"customAgent"},
				},
				Body: nil,
			},
			proxyClient: &ProxyClient{
				Signer:        v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				Client:        &mockHTTPClient{},
				CustomHeaders: http.Header{"Custom-Header": []string{"customValueCustom"}},
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "execute-api.us-west-2.amazonaws.com",
					Header: http.Header{
						//Ensure the custom header doesn't overwrite an existing header
						"Custom-Header": []string{"customValue"},
						"User-Agent":    []string{"customAgent"},
					},
				},
			},
		},
		{
			name: "should return request when everything 👍 for apigateway subdomin",
			request: &http.Request{
				Method: "GET",
				URL:    &url.URL{},
				Host:   "abc1defg2h3.execute-api.us-west-2.amazonaws.com",
				Body:   nil,
			},
			proxyClient: &ProxyClient{
				Signer: v4.NewSigner(credentials.NewCredentials(&mockProvider{})),
				Client: &mockHTTPClient{},
			},
			want: &want{
				resp: &http.Response{},
				err:  nil,
				request: &http.Request{
					Host: "abc1defg2h3.execute-api.us-west-2.amazonaws.com",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err :=
				tt.proxyClient.Do(tt.request)

			assert.Equal(t, tt.want.resp, resp)
			assert.Equal(t, tt.want.err, err)

			proxyRequest := tt.proxyClient.Client.(*mockHTTPClient).Request

			assert.True(t, verifyRequest(proxyRequest, tt.want.request))
			if proxyRequest == nil {
				return
			}

			// Ensure specific headers are propagated (or not in certain cases) to the proxy request
			for kk, vv := range tt.want.request.Header {
				assert.Equal(t, vv, proxyRequest.Header[kk])
			}

			// Ensure encoding is propagated to the proxy request.
			assert.Equal(t, chunked(tt.request.TransferEncoding), chunked(proxyRequest.TransferEncoding))
			if chunked(tt.request.TransferEncoding) {
				assert.Equal(t, tt.request.TransferEncoding, proxyRequest.TransferEncoding)
			} else {
				// Ensure content length is propagated to the proxy request.
				assert.Equal(t, tt.request.ContentLength, proxyRequest.ContentLength)

				// If this assertion is not true, then Go http client will use
				// TransferEncoding: chunked, which may not be supported by AWS
				// services like S3.
				if tt.request.ContentLength == 0 {
					assert.Equal(t, []string{"identity"}, proxyRequest.TransferEncoding)
				}
			}

			// Proxied request bodies should be at least as large as the original.
			if tt.request.Body != nil {
				ttBody, ttErr := io.ReadAll(tt.request.Body)
				if proxyRequest.Body != nil {
					proxyBody, proxyErr := io.ReadAll(proxyRequest.Body)
					assert.Equal(t, ttErr, proxyErr)
					assert.True(t, len(proxyBody) >= len(ttBody))
				} else {
					assert.Equal(t, 0, len(ttBody))
				}
			}

		})
	}
}

func verifyRequest(received *http.Request, expected *http.Request) bool {
	if expected == nil {
		return received == nil
	}

	return received.Host == expected.Host
}

var (
	s3Endpoint = &endpoints.ResolvedEndpoint{SigningName: "s3", SigningRegion: "us-east-1", SigningMethod: "s3v4"}
	esEndpoint = &endpoints.ResolvedEndpoint{SigningName: "es", SigningRegion: "us-east-1", SigningMethod: "v4"}
)

func newSignTestRequest(t *testing.T, path string) *http.Request {
	req, err := http.NewRequest("GET", "https://example.amazonaws.com"+path, nil)
	assert.NoError(t, err)
	return req
}

// The proxy shares one ProxyClient (and one *v4.Signer) between all requests,
// so signing S3 and non-S3 requests at the same time must not touch shared
// signer state. Run with -race to catch regressions.
func TestProxyClient_SignConcurrentS3AndNonS3(t *testing.T) {
	p := &ProxyClient{
		Signer: v4.NewSigner(credentials.NewStaticCredentials("AKID", "SECRET", "")),
	}

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			assert.NoError(t, p.sign(newSignTestRequest(t, "/bucket/2026-01-01T00:00:00.json"), s3Endpoint))
		}()
		go func() {
			defer wg.Done()
			assert.NoError(t, p.sign(newSignTestRequest(t, "/index/_doc/a:b"), esEndpoint))
		}()
	}
	wg.Wait()

	assert.False(t, p.Signer.DisableURIPathEscaping, "shared signer must not be modified")
}

func TestProxyClient_SignS3PathIsNotEscapedTwice(t *testing.T) {
	creds := credentials.NewStaticCredentials("AKID", "SECRET", "")
	p := &ProxyClient{Signer: v4.NewSigner(creds)}

	req := newSignTestRequest(t, "/bucket/2026-01-01T00:00:00.json")
	assert.NoError(t, p.sign(req, s3Endpoint))
	assert.False(t, p.Signer.DisableURIPathEscaping)

	signedAt, err := time.Parse("20060102T150405Z", req.Header.Get("X-Amz-Date"))
	assert.NoError(t, err)

	expected := newSignTestRequest(t, "/bucket/2026-01-01T00:00:00.json")
	expected.URL.RawPath = rest.EscapePath(expected.URL.Path, false)
	s3Signer := v4.NewSigner(creds, func(s *v4.Signer) { s.DisableURIPathEscaping = true })
	_, err = s3Signer.Sign(expected, nil, "s3", "us-east-1", signedAt)
	assert.NoError(t, err)

	assert.Equal(t, expected.Header.Get("Authorization"), req.Header.Get("Authorization"))
}
