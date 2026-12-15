package webapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"onessh/internal/events"
)

func TestShutdownStreamsCancelsAndWaits(t *testing.T) {
	api := &API{}
	terminalCtx, cancelTerminal := context.WithCancel(context.Background())
	defer cancelTerminal()
	id, ok := api.streams.register(cancelTerminal)
	if !ok {
		t.Fatal("首次注册终端失败")
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), time.Second)
	defer cancelShutdown()
	done := make(chan error, 1)
	go func() { done <- api.ShutdownStreams(shutdownCtx) }()

	select {
	case <-terminalCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("停机没有取消活动终端")
	}
	select {
	case err := <-done:
		t.Fatalf("终端仍登记时停机提前返回: %v", err)
	case <-time.After(10 * time.Millisecond):
	}

	api.streams.remove(id)
	if err := <-done; err != nil {
		t.Fatalf("等待终端退出失败: %v", err)
	}
	if _, ok := api.streams.register(func() {}); ok {
		t.Fatal("停机后仍允许注册新终端")
	}
}

func TestShutdownStreamsClosesIdleSSE(t *testing.T) {
	api := &API{Events: events.New()}
	server := httptest.NewServer(api.Handler())
	defer server.Close()
	client := server.Client()
	client.Timeout = 5 * time.Second
	resp, err := client.Get(server.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("活动流未建立: %s", resp.Status)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := api.ShutdownStreams(ctx); err != nil {
		t.Fatal(err)
	}
	if err := server.Config.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalForwarderDrainsBothStreams(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var output strings.Builder
	forward := terminalForwarder(cancel, func(data []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := output.Write(data)
		return err
	}, func(err error) { t.Fatal(err) })
	forward(strings.NewReader(""))
	if ctx.Err() != nil {
		t.Fatal("第一路 EOF 提前取消了会话")
	}
	forward(strings.NewReader("last line\n"))
	if output.String() != "last line\n" || ctx.Err() == nil {
		t.Fatalf("输出 %q，第二路 EOF 后的会话状态 %v", output.String(), ctx.Err())
	}
}
