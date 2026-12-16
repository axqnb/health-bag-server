package diagnosis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"gorm.io/gorm"
)

var errTooManyTasks = errors.New("分析范围超过 20000 个任务，请缩短时间范围")

func diagnosisWindow(query url.Values) (window, error) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	scope := window{From: today.AddDate(0, 0, -6), To: today.AddDate(0, 0, 1), Days: 7, Replay: query.Get("replay") == "1"}
	for key, target := range map[string]*time.Time{"from": &scope.From, "to": &scope.To} {
		if value := query.Get(key); value != "" {
			parsed, err := time.Parse(time.RFC3339, value)
			if err != nil {
				return window{}, errors.New("日期格式无效")
			}
			*target = parsed.UTC()
		}
	}
	if value := query.Get("history"); value != "" {
		scope.Days, _ = strconv.Atoi(value)
	}
	if (scope.Days != 3 && scope.Days != 7 && scope.Days != 14) || !scope.From.Before(scope.To) || scope.To.Sub(scope.From) > 31*24*time.Hour {
		return window{}, errors.New("分析范围须在 31 天以内，历史窗口可选 3、7 或 14 天")
	}
	return scope, nil
}

func ServeSite(ctx context.Context, db *gorm.DB, address string, frontend *Frontend, ready func()) error {
	host, _, err := net.SplitHostPort(address)
	ip := net.ParseIP(host)
	if err != nil || ip == nil || ip.IsUnspecified() {
		return errors.New("请指定具体的监听 IP 和端口，例如 127.0.0.1:8090")
	}
	if frontend == nil {
		return errors.New("前端目录尚未加载")
	}
	if db == nil {
		return errors.New("数据库尚未初始化")
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler: handler(db, listener.Addr().String(), frontend), ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout: 35 * time.Second, IdleTimeout: 30 * time.Second,
	}
	stopped := make(chan struct{})
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if server.Shutdown(shutdown) != nil {
				_ = server.Close()
			}
		case <-stopped:
		}
	}()
	fmt.Printf("AGV 运维平台已启动：http://%s/\n", listener.Addr())
	if ready != nil {
		ready()
	}
	err = server.Serve(listener)
	close(stopped)
	<-shutdownDone
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func handler(db *gorm.DB, host string, frontend *Frontend) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /{$}", frontend)
	mux.Handle("GET /assets/", frontend)
	mux.HandleFunc("POST /api/diagnosis/ai", serveAIReport(db))
	mux.HandleFunc("GET /api/diagnosis", func(w http.ResponseWriter, r *http.Request) {
		scope, err := diagnosisWindow(r.URL.Query())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		report, err := readReport(ctx, db, scope)
		if errors.Is(err, errTooManyTasks) {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		if err != nil {
			log.Printf("读取离线诊断数据失败：%v", err)
			http.Error(w, "读取任务指标失败，请检查数据库和导入状态", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(struct {
			Version     string `json:"version"`
			From        int64  `json:"from"`
			To          int64  `json:"to"`
			HistoryFrom int64  `json:"historyFrom"`
			reportResult
		}{ruleVersion, scope.From.Unix(), scope.To.Unix(), scope.From.AddDate(0, 0, -scope.Days).Unix(), report})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "请使用启动日志中的本地地址", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}
