// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func sseServer(t *testing.T, handler func(w http.ResponseWriter, flush func())) *OpenAICompatibleClient {
	t.Helper()
	return sseServerCtx(t, func(w http.ResponseWriter, flush func(), _ context.Context) { handler(w, flush) })
}

// sseServerCtx also hands the handler the request context so a long-running
// fake stops when the client disconnects, like a real server would.
func sseServerCtx(t *testing.T, handler func(w http.ResponseWriter, flush func(), ctx context.Context)) *OpenAICompatibleClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/v1/chat/completions") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		handler(w, func() { w.(http.Flusher).Flush() }, r.Context())
	}))
	t.Cleanup(srv.Close)
	return NewOpenAICompatibleClient(srv.URL, "", "test-model")
}

func chunk(content string) string {
	return fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", content)
}

func TestStreamDeliversPiecesInOrderAndReturnsFullText(t *testing.T) {
	c := sseServer(t, func(w http.ResponseWriter, flush func()) {
		for _, p := range []string{"The ", "rate ", "changed."} {
			fmt.Fprint(w, chunk(p))
			flush()
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	var got []string
	full, err := c.Stream(context.Background(), "sys", "user", func(s string) { got = append(got, s) })
	if err != nil {
		t.Fatal(err)
	}
	if full != "The rate changed." || strings.Join(got, "|") != "The |rate |changed." {
		t.Fatalf("full=%q pieces=%v", full, got)
	}
}

func TestStreamSendsStreamTrueAndIgnoresReasoningContent(t *testing.T) {
	var sawStreamFlag bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		sawStreamFlag = strings.Contains(string(buf[:n]), `"stream":true`)
		fmt.Fprint(w, `data: {"choices":[{"delta":{"reasoning_content":"secret chain of thought"}}]}`+"\n\n")
		fmt.Fprint(w, chunk("Final answer."))
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	var pieces []string
	full, err := NewOpenAICompatibleClient(srv.URL, "", "m").Stream(context.Background(), "s", "u", func(s string) { pieces = append(pieces, s) })
	if err != nil {
		t.Fatal(err)
	}
	if !sawStreamFlag {
		t.Error(`request did not set "stream": true`)
	}
	if full != "Final answer." || len(pieces) != 1 {
		t.Fatalf("reasoning tokens leaked into the answer: full=%q pieces=%v", full, pieces)
	}
}

func TestStreamEndsCleanlyWithoutDoneMarker(t *testing.T) {
	c := sseServer(t, func(w http.ResponseWriter, flush func()) { fmt.Fprint(w, chunk("only text")) })
	full, err := c.Stream(context.Background(), "s", "u", func(string) {})
	if err != nil || full != "only text" {
		t.Fatalf("full=%q err=%v", full, err)
	}
}

func TestStreamHandlesLinesLargerThanScannerLimit(t *testing.T) {
	big := strings.Repeat("x", 200_000) // one SSE line well past bufio.Scanner's 64KB token limit
	c := sseServer(t, func(w http.ResponseWriter, flush func()) {
		fmt.Fprint(w, chunk(big))
		fmt.Fprint(w, chunk(" tail"))
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	full, err := c.Stream(context.Background(), "s", "u", func(string) {})
	if err != nil {
		t.Fatalf("a long line aborted the stream: %v", err)
	}
	if len(full) != len(big)+len(" tail") {
		t.Fatalf("answer truncated: got %d bytes, want %d", len(full), len(big)+5)
	}
}

func TestStreamMidStreamProviderErrorIsReportedWithPartialText(t *testing.T) {
	c := sseServer(t, func(w http.ResponseWriter, flush func()) {
		fmt.Fprint(w, chunk("half an ans"))
		fmt.Fprint(w, `data: {"error":{"message":"model overloaded"}}`+"\n\n")
	})
	full, err := c.Stream(context.Background(), "s", "u", func(string) {})
	if err == nil || !strings.Contains(err.Error(), "model overloaded") {
		t.Fatalf("expected the provider error, got %v", err)
	}
	if full != "half an ans" {
		t.Fatalf("partial text should accompany the error, got %q", full)
	}
}

func TestStreamHTTPErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"bad key"}`, http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, err := NewOpenAICompatibleClient(srv.URL, "", "m").Stream(context.Background(), "s", "u", func(string) {})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("want a status-401 error, got %v", err)
	}
}

func TestStreamStopsWhenContextCancelled(t *testing.T) {
	c := sseServerCtx(t, func(w http.ResponseWriter, flush func(), ctx context.Context) {
		for i := 0; i < 1000; i++ {
			select {
			case <-ctx.Done():
				return
			default:
			}
			fmt.Fprint(w, chunk("tick "))
			flush()
			time.Sleep(10 * time.Millisecond)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	pieces := 0
	done := make(chan error, 1)
	go func() {
		_, err := c.Stream(ctx, "s", "u", func(string) {
			pieces++
			if pieces == 3 {
				cancel()
			}
		})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled stream must return an error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not stop after cancellation")
	}
	if pieces > 50 {
		t.Fatalf("kept consuming after cancel: %d pieces", pieces)
	}
}

// compile-time guarantee that the provider used for local models streams, so
// RootCauseChatStream picks the incremental path for it.
var _ StreamingClient = (*OpenAICompatibleClient)(nil)
