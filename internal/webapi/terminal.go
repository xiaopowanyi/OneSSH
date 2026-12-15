package webapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"onessh/internal/execx"
)

type terminalMessage struct {
	Type string `json:"type"`
	Data string `json:"data"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

func (a *API) terminal(w http.ResponseWriter, r *http.Request) {
	host := r.URL.Query().Get("host")
	if _, err := a.Store.GetHostByName(r.Context(), host); err != nil {
		apiError(w, 404, err)
		return
	}
	client, err := a.Pool.Get(r.Context(), host)
	if err != nil {
		apiError(w, 502, err)
		return
	}
	session, err := client.NewSession()
	if err != nil {
		apiError(w, 502, err)
		return
	}
	defer session.Close()
	cols, _ := strconv.Atoi(r.URL.Query().Get("cols"))
	rows, _ := strconv.Atoi(r.URL.Query().Get("rows"))
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 30
	}
	if err = session.RequestPty("xterm-256color", rows, cols, sshTerminalModes); err != nil {
		apiError(w, 502, err)
		return
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		apiError(w, 502, err)
		return
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		apiError(w, 502, err)
		return
	}
	// StdoutPipe 并不会写入 session.Stdout，所以不能拿 session.Stdout 给 Stderr 赋值：
	// 那样只是赋了一个 nil，随后被换成 io.Discard，远端 stderr 会被静默丢弃。
	stderr, err := session.StderrPipe()
	if err != nil {
		apiError(w, 502, err)
		return
	}
	// ?cwd= 让「在此处打开终端」直接落在目标目录；目录不存在时 cd 失败也照样进入 shell。
	// 脚本显式交给 /bin/sh 执行：登录 shell 是 fish、csh 之类的非 POSIX shell 时也能解析，
	// 最后再 exec 回用户自己的登录 shell。
	if cwd := strings.TrimSpace(r.URL.Query().Get("cwd")); cwd != "" {
		script := "cd -- " + execx.SHQ(cwd) + " 2>/dev/null; exec \"${SHELL:-/bin/sh}\" -l"
		err = session.Start("/bin/sh -c " + execx.SHQ(script))
	} else {
		err = session.Shell()
	}
	if err != nil {
		apiError(w, 502, err)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	terminalID, ok := a.streams.register(cancel)
	if !ok {
		_ = conn.Close(websocket.StatusGoingAway, "server shutting down")
		return
	}
	defer a.streams.remove(terminalID)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		conn.CloseNow()
		_ = session.Close()
		workers.Wait()
	}()
	// 心跳：防止反向代理与 NAT 在终端空闲时把连接悄悄掐掉
	workers.Add(1)
	go func() {
		defer workers.Done()
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pingCtx, done := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Ping(pingCtx)
				done()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	if a.Events != nil {
		a.Events.Publish("terminal", map[string]any{"host": host, "action": "open"})
		defer a.Events.Publish("terminal", map[string]any{"host": host, "action": "close"})
	}
	forward := terminalForwarder(cancel, func(data []byte) error {
		return conn.Write(ctx, websocket.MessageBinary, data)
	}, func(err error) {
		_ = conn.Close(websocket.StatusInternalError, err.Error())
	})
	workers.Go(func() { forward(stdout) })
	workers.Go(func() { forward(stderr) })
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var msg terminalMessage
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "ping":
			continue
		case "input":
			_, _ = io.WriteString(stdin, msg.Data)
		case "resize":
			if msg.Cols > 0 && msg.Rows > 0 {
				_ = session.WindowChange(msg.Rows, msg.Cols)
			}
		}
	}
}

// 两路输出共享一个 WebSocket。单路 EOF 只结束该路，读写失败才提前结束会话。
func terminalForwarder(cancel context.CancelFunc, write func([]byte) error, readFailed func(error)) func(io.Reader) {
	var writeMu sync.Mutex
	var remaining atomic.Int32
	remaining.Store(2)
	return func(stream io.Reader) {
		buf := make([]byte, 4096)
		for {
			n, err := stream.Read(buf)
			if n > 0 {
				writeMu.Lock()
				writeErr := write(buf[:n])
				writeMu.Unlock()
				if writeErr != nil {
					cancel()
					return
				}
			}
			if err == io.EOF {
				if remaining.Add(-1) == 0 {
					cancel()
				}
				return
			}
			if err != nil {
				writeMu.Lock()
				readFailed(err)
				writeMu.Unlock()
				cancel()
				return
			}
		}
	}
}
