package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

type editor struct {
	token string
	mu    sync.Mutex
	state *session
}

func send(w http.ResponseWriter, status int, data any) {
	b, err := json.Marshal(data)
	if err != nil || len(b) > maxMessage {
		status = http.StatusInternalServerError
		b = []byte(`{"error":"响应过大，请减少加载的角色数量"}`)
	}
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func (h *editor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	fail := func(status int, msg string) { send(w, status, map[string]string{"error": msg}) }
	if h.token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+h.token)) != 1 {
		fail(401, "模块会话无效，请重新启动编辑器")
		return
	}
	if r.URL.Path != "/xcsave/editor" {
		fail(404, "接口不存在")
		return
	}
	var body struct {
		ID     *string `json:"workspaceId"`
		Values values  `json:"values"`
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMessage))
		decoder.UseNumber()
		decoder.DisallowUnknownFields()
		err := decoder.Decode(&body)
		if err == nil && decoder.Decode(new(any)) != io.EOF {
			err = errors.New("多余内容")
		}
		if err != nil || body.ID == nil || body.Values == nil {
			fail(400, "需要不超过 1 MiB 的 JSON 对象，包含 workspaceId 和完整 values")
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		fail(405, "仅支持读取或保存")
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.state
	if body.ID != nil && *body.ID != s.id {
		fail(409, "工作区 ID 不匹配")
		return
	}
	if len(s.slots) > 0 {
		if err := s.unchanged(); err != nil {
			fail(409, err.Error())
			return
		}
	}
	doc := s.document()
	if r.Method == http.MethodPost {
		saved, err := s.submit(doc, body.Values)
		if err != nil {
			code := 400
			var fileErr *os.PathError
			if errors.Is(err, errConflict) {
				code = 409
			} else if errors.As(err, &fileErr) {
				code = 500
				if s.id != "" {
					err = errors.New("工作区文件读写失败，请检查权限与备份并重新打开模块")
				}
			}
			fail(code, err.Error())
			return
		}
		doc = saved
	}
	send(w, 200, doc)
}

func main() {
	token := os.Getenv("XCSAVE_MODULE_TOKEN")
	port, err := strconv.Atoi(os.Getenv("XCSAVE_PORT"))
	if token == "" || err != nil || port < 1 || port > 65535 {
		log.Fatal("请在 xcsave 的「模块管理」安装并启动此编辑器。")
	}
	h := &editor{token: token, state: startup()}
	server := &http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", port), Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Second, WriteTimeout: 18 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
