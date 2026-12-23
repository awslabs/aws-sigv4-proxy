package handler

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go/aws/credentials"
	v4 "github.com/aws/aws-sdk-go/aws/signer/v4"
	"github.com/stretchr/testify/assert"
)

// zeroReader returns size zero bytes without allocating them.
type zeroReader struct {
	remaining int64
}

func (z *zeroReader) Read(p []byte) (int, error) {
	if z.remaining == 0 {
		return 0, io.EOF
	}
	n := min(int64(len(p)), z.remaining)
	clear(p[:n])
	z.remaining -= n
	return int(n), nil
}

func (z *zeroReader) Close() error { return nil }

// failingReader returns data, then err.
type failingReader struct {
	data []byte
	err  error
}

func (f *failingReader) Read(p []byte) (int, error) {
	if len(f.data) == 0 {
		return 0, f.err
	}
	n := copy(p, f.data)
	f.data = f.data[n:]
	return n, nil
}

func (f *failingReader) Close() error { return nil }

func serveResponse(t *testing.T, resp *http.Response) *httptest.Server {
	srv := httptest.NewServer(&Handler{ProxyClient: &mockProxyClient{Response: resp}})
	t.Cleanup(srv.Close)
	return srv
}

func TestHandler_StreamsEachEventAsItArrives(t *testing.T) {
	for _, tc := range []struct {
		name          string
		contentType   string
		contentLength int64
	}{
		{"server-sent events", "text/event-stream", -1},
		{"server-sent events with a length", "text/event-stream", 1 << 20},
		{"AWS event stream", "application/vnd.amazon.eventstream", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstreamBody, upstream := io.Pipe()
			srv := serveResponse(t, &http.Response{
				StatusCode:    http.StatusOK,
				Header:        http.Header{"Content-Type": {tc.contentType}},
				ContentLength: tc.contentLength,
				Body:          upstreamBody,
			})
			defer upstream.Close()

			go upstream.Write([]byte("event 1\n"))
			resp, err := http.Get(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			events := bufio.NewReader(resp.Body)

			// Each event must reach the client before the upstream sends the next one.
			for i := 1; i <= 3; i++ {
				if i > 1 {
					go upstream.Write([]byte("event " + strconv.Itoa(i) + "\n"))
				}
				line := make(chan string, 1)
				go func() {
					s, _ := events.ReadString('\n')
					line <- s
				}()
				select {
				case got := <-line:
					assert.Equal(t, "event "+strconv.Itoa(i)+"\n", got)
				case <-time.After(5 * time.Second):
					t.Fatalf("event %d was not delivered while the stream was open", i)
				}
			}
		})
	}
}

func TestHandler_StreamsLargeResponseWithBoundedMemory(t *testing.T) {
	const size = 1 << 30
	srv := serveResponse(t, &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Length": {strconv.Itoa(size)}, "Etag": {`"abc"`}},
		ContentLength: size,
		Body:          &zeroReader{remaining: size},
	})

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	runtime.ReadMemStats(&after)

	if err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, int64(size), n)
	assert.Equal(t, int64(size), resp.ContentLength)
	assert.Empty(t, resp.TransferEncoding)
	assert.Equal(t, `"abc"`, resp.Header.Get("Etag"))
	// Allocations of the whole request, client included, stay far below the body size.
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(16<<20))
}

func TestHandler_PreservesStatusOfEmptyResponses(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNoContent, http.StatusNotModified, http.StatusNotFound} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			srv := serveResponse(t, &http.Response{
				StatusCode: status,
				Header:     http.Header{"X-Test": {"1"}},
				Body:       io.NopCloser(bytes.NewReader(nil)),
			})

			resp, err := http.Get(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()

			if err != nil {
				t.Fatal(err)
			}
			assert.Equal(t, status, resp.StatusCode)
			assert.Equal(t, "1", resp.Header.Get("X-Test"))
			assert.Empty(t, body)
		})
	}
}

func TestHandler_UpstreamErrorBeforeFirstByteReturns500(t *testing.T) {
	srv := serveResponse(t, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"X-Upstream": {"1"}},
		Body:       &failingReader{err: errors.New("connection reset")},
	})

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Empty(t, resp.Header.Get("X-Upstream"))
	assert.Equal(t, "error while reading response from upstream - connection reset", string(body))
}

func TestHandler_UpstreamErrorMidStreamTruncatesResponse(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 300*1024)
	for _, tc := range []struct {
		name          string
		header        http.Header
		contentLength int64
	}{
		{"known length", http.Header{"Content-Length": {strconv.Itoa(2 * len(data))}}, int64(2 * len(data))},
		{"chunked", http.Header{}, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := serveResponse(t, &http.Response{
				StatusCode:    http.StatusOK,
				Header:        tc.header,
				ContentLength: tc.contentLength,
				Body:          &failingReader{data: append([]byte(nil), data...), err: errors.New("connection reset")},
			})

			resp, err := http.Get(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()

			assert.Equal(t, http.StatusOK, resp.StatusCode)
			assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
			assert.Equal(t, data, body)
		})
	}
}

func TestHandler_ClientDisconnectCancelsUpstreamRequest(t *testing.T) {
	cancelled := make(chan struct{})
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("event 1\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(cancelled)
	}))
	defer upstream.Close()

	proxy := httptest.NewServer(&Handler{ProxyClient: &ProxyClient{
		Signer: v4.NewSigner(credentials.NewStaticCredentials("AKID", "SECRET", "")),
		Client: &http.Client{Transport: &http.Transport{
			// The upstream uses httptest's self-signed certificate.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		}},
		HostOverride:        strings.TrimPrefix(upstream.URL, "https://"),
		SigningNameOverride: "execute-api",
		RegionOverride:      "us-east-1",
	}})
	defer proxy.Close()

	resp, err := http.Get(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, "event 1\n", line)
	resp.Body.Close()

	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream request was not cancelled after the client disconnected")
	}
}
