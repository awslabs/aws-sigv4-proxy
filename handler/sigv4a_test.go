package handler

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/smithy-go/aws-http-auth/sigv4a"
	httpauthv4 "github.com/aws/smithy-go/aws-http-auth/v4"
	"github.com/stretchr/testify/assert"
)

func newSigV4AProxyClient(m *mockHTTPClient, regionSet []string, unsigned bool) *ProxyClient {
	return &ProxyClient{
		Client:              m,
		SigningNameOverride: "vpc-lattice-svcs",
		SigV4A: sigv4a.New(func(o *httpauthv4.SignerOptions) {
			o.AddPayloadHashHeader = true
		}),
		Credentials:     credentials.NewStaticCredentials("AKIDEXAMPLE", "SECRETEXAMPLE", "TOKENEXAMPLE"),
		RegionSet:       regionSet,
		UnsignedPayload: unsigned,
	}
}

func TestProxyClient_SigV4A(t *testing.T) {
	m := &mockHTTPClient{}
	p := newSigV4AProxyClient(m, []string{"*"}, true)

	req := &http.Request{
		Method: "POST",
		URL:    &url.URL{Path: "/hello"},
		Host:   "poc-dev-b-0123.7d67968.vpc-lattice-svcs.ca-central-1.on.aws",
		Body:   io.NopCloser(strings.NewReader("payload")),
	}

	_, err := p.Do(req)
	assert.NoError(t, err)

	out := m.Request
	assert.Equal(t, "https", out.URL.Scheme)
	assert.Equal(t, req.Host, out.URL.Host)

	auth := out.Header.Get("Authorization")
	assert.True(t, strings.HasPrefix(auth, "AWS4-ECDSA-P256-SHA256 Credential=AKIDEXAMPLE/"), auth)
	assert.Contains(t, auth, "/vpc-lattice-svcs/aws4_request")
	assert.NotContains(t, auth, "ca-central-1", "SigV4A credential scope has no Region")
	assert.Contains(t, auth, "x-amz-region-set")
	assert.Equal(t, "*", out.Header.Get("X-Amz-Region-Set"))
	assert.Equal(t, "TOKENEXAMPLE", out.Header.Get("X-Amz-Security-Token"))
	assert.Equal(t, "UNSIGNED-PAYLOAD", out.Header.Get("X-Amz-Content-Sha256"))
	assert.NotEmpty(t, out.Header.Get("X-Amz-Date"))

	body, err := io.ReadAll(out.Body)
	assert.NoError(t, err)
	assert.Equal(t, "payload", string(body), "the body is still sent after signing")
}

func TestProxyClient_SigV4ARegionList(t *testing.T) {
	m := &mockHTTPClient{}
	p := newSigV4AProxyClient(m, []string{"us-east-1", "ca-central-1"}, false)

	req := &http.Request{Method: "GET", URL: &url.URL{Path: "/"}, Host: "svc.example.on.aws"}
	_, err := p.Do(req)
	assert.NoError(t, err)

	out := m.Request
	assert.Equal(t, "us-east-1,ca-central-1", out.Header.Get("X-Amz-Region-Set"))
	// Signed payload: SHA-256 of the empty body, hex.
	assert.Equal(t, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", out.Header.Get("X-Amz-Content-Sha256"))
}

func TestProxyClient_SigV4ANoCredentials(t *testing.T) {
	m := &mockHTTPClient{}
	p := newSigV4AProxyClient(m, []string{"*"}, true)
	p.Credentials = nil

	req := &http.Request{Method: "GET", URL: &url.URL{Path: "/"}, Host: "svc.example.on.aws"}
	_, err := p.Do(req)
	assert.Error(t, err)
	assert.Nil(t, m.Request, "nothing is sent unsigned")
}
