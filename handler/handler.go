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
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"sync"

	log "github.com/sirupsen/logrus"
)

type Handler struct {
	ProxyClient Client
}

// Response bodies are copied to the client through pooled buffers, so memory per
// request is bounded by the buffer size instead of the response size.
var responseBufferPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 128*1024)
		return &buf
	},
}

func (h *Handler) write(w http.ResponseWriter, status int, body []byte) {
	w.WriteHeader(status)
	w.Write(body)
}

// isFlushedPerWrite reports whether each chunk must reach the client as soon as
// it is read. It uses the same rule as httputil.ReverseProxy, which covers SSE
// and AWS event streams (application/vnd.amazon.eventstream, sent chunked).
func isFlushedPerWrite(resp *http.Response) bool {
	if mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mediaType == "text/event-stream" {
		return true
	}
	return resp.ContentLength == -1
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	resp, err := h.ProxyClient.Do(r)
	if err != nil {
		errorMsg := "unable to proxy request"
		log.WithError(err).Error(errorMsg)
		h.write(w, http.StatusBadGateway, []byte(fmt.Sprintf("%v - %v", errorMsg, err.Error())))
		return
	}
	defer resp.Body.Close()

	bufPtr := responseBufferPool.Get().(*[]byte)
	defer responseBufferPool.Put(bufPtr)
	buf := *bufPtr

	// Read the first chunk before sending headers, so that a failure before any
	// data arrives can still be reported with an error status.
	n, readErr := io.ReadAtLeast(resp.Body, buf, 1)
	if n == 0 && !errors.Is(readErr, io.EOF) {
		errorMsg := "error while reading response from upstream"
		log.WithError(readErr).Error(errorMsg)
		h.write(w, http.StatusInternalServerError, []byte(fmt.Sprintf("%v - %v", errorMsg, readErr.Error())))
		return
	}

	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)

	var flusher http.Flusher
	if isFlushedPerWrite(resp) {
		flusher, _ = w.(http.Flusher)
	}
	for {
		if n > 0 {
			if _, err := w.Write(buf[:n]); err != nil {
				log.WithError(err).Error("error while writing response to client")
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if errors.Is(readErr, io.EOF) {
			return
		}
		if readErr != nil {
			// The status and part of the body are already sent. Abort the
			// connection so the client sees a truncated response instead of a
			// complete one.
			log.WithError(readErr).Error("error while streaming response from upstream")
			panic(http.ErrAbortHandler)
		}
		n, readErr = resp.Body.Read(buf)
	}
}
