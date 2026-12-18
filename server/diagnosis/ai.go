package diagnosis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"time"

	"gorm.io/gorm"
)

const maxAIEvidence = 100

type aiFilters struct {
	Robot         string `json:"robot"`
	Path          string `json:"path"`
	Category      string `json:"category"`
	Action        string `json:"action"`
	Algorithm     string `json:"algorithm"`
	OnlyAnomalies bool   `json:"onlyAnomalies"`
}

type aiEvidence struct {
	Robot           int64            `json:"vehicle_id"`
	StartID         uint32           `json:"start_point"`
	FinishID        uint32           `json:"end_point"`
	Load            string           `json:"load,omitempty"`
	Category        string           `json:"category"`
	Subject         string           `json:"subject,omitempty"`
	Metric          string           `json:"metric"`
	Unit            string           `json:"unit"`
	Value           *float64         `json:"current_value"`
	TaskID          uint64           `json:"task_id"`
	From            time.Time        `json:"start_utc"`
	To              time.Time        `json:"end_utc"`
	Samples         int64            `json:"valid_samples"`
	PairRate        *float64         `json:"pair_rate,omitempty"`
	Median          *float64         `json:"history_median"`
	HistoryP95      *float64         `json:"history_p95"`
	Upper           *float64         `json:"diagnostic_upper_limit"`
	History         int              `json:"history_samples"`
	HistoryDays     int              `json:"history_days"`
	Type            string           `json:"finding"`
	Action          string           `json:"existing_suggestion"`
	Algorithm       string           `json:"algorithm"`
	Score           *float64         `json:"algorithm_score,omitempty"`
	ScoreLimit      *float64         `json:"algorithm_score_limit,omitempty"`
	Evaluation      *distribution    `json:"evaluation_distribution,omitempty"`
	PointComparison *pointComparison `json:"arrival_point_comparison,omitempty"`
	abnormal        bool
}

type aiInput struct {
	From            time.Time           `json:"evaluation_start_utc"`
	To              time.Time           `json:"evaluation_end_utc_exclusive"`
	Total           int                 `json:"matching_results"`
	Abnormal        int                 `json:"matching_anomaly_results"`
	NoBaseline      int                 `json:"matching_results_without_threshold"`
	OnlyAnomalies   bool                `json:"anomalies_only"`
	FullRangeReplay []algorithmCoverage `json:"replay_coverage_before_table_filters,omitempty"`
	Evidence        []aiEvidence        `json:"included_results"`
}

func serveAIReport(db *gorm.DB) http.HandlerFunc {
	active := make(chan struct{}, 1)
	return func(w http.ResponseWriter, r *http.Request) {
		if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/json" {
			http.Error(w, "AI 分析请求须使用 JSON", http.StatusUnsupportedMediaType)
			return
		}
		scope, err := diagnosisWindow(r.URL.Query())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var filters *aiFilters
		body := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		body.DisallowUnknownFields()
		if err := body.Decode(&filters); err != nil || filters == nil || body.Decode(new(any)) != io.EOF {
			http.Error(w, "AI 分析筛选条件无效", http.StatusBadRequest)
			return
		}
		select {
		case active <- struct{}{}:
			defer func() { <-active }()
		default:
			http.Error(w, "已有 AI 分析正在运行，请稍后再试", http.StatusTooManyRequests)
			return
		}
		// 清除当前 AI 请求的 HTTP 写入期限，由请求上下文控制取消。
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		queryCtx, stopQuery := context.WithTimeout(r.Context(), 25*time.Second)
		results, err := readReport(queryCtx, db, scope)
		stopQuery()
		if errors.Is(err, errTooManyTasks) {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		if err != nil {
			log.Printf("读取 AI 分析指标失败：%v", err)
			http.Error(w, "读取任务指标失败，请检查数据库和导入状态", http.StatusInternalServerError)
			return
		}
		input := summarizeForAI(results, scope, *filters)
		if input.Total == 0 {
			http.Error(w, "当前筛选范围没有可供分析的诊断结果", http.StatusUnprocessableEntity)
			return
		}
		report, err := runClaude(r.Context(), input)
		if r.Context().Err() != nil {
			return
		}
		if err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, errClaudeUnavailable) {
				status = http.StatusServiceUnavailable
			}
			http.Error(w, err.Error(), status)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(struct {
			Report   aiReport `json:"report"`
			Included int      `json:"included"`
			Total    int      `json:"total"`
		}{report, len(input.Evidence), input.Total})
	}
}

func summarizeForAI(results reportResult, scope window, filters aiFilters) aiInput {
	input := aiInput{From: scope.From, To: scope.To, OnlyAnomalies: filters.OnlyAnomalies, FullRangeReplay: results.Replay}
	from, to := float64(scope.From.Unix()), float64(scope.To.Unix())
	for _, s := range results.Series {
		if (filters.Robot != "" && filters.Robot != strconv.FormatInt(s.Group.RobotID, 10)) ||
			(filters.Path != "" && filters.Path != fmt.Sprintf("%d → %d", s.Group.StartID, s.Group.FinishID)) ||
			(filters.Category != "" && filters.Category != s.Metric.Category) {
			continue
		}
		if len(s.Findings) > 0 {
			for _, f := range s.Findings {
				input.add(s, f, true, filters)
			}
		} else if !filters.OnlyAnomalies {
			for i := len(s.Points) - 1; i >= 0; i-- {
				if eligibleValue(s.Points[i], from, to) {
					label := "未触发异常"
					if s.Baseline.Upper == nil {
						label = "历史基线不足"
					}
					input.add(s, finding{Type: label, Action: "继续观察", Algorithm: s.Algorithm, First: i, Last: i, Peak: i}, false, filters)
					break
				}
			}
		}
	}
	sort.SliceStable(input.Evidence, func(i, j int) bool {
		a, b := input.Evidence[i], input.Evidence[j]
		if a.abnormal != b.abnormal {
			return a.abnormal
		}
		priority := func(action string) int {
			switch action {
			case "研发介入":
				return 2
			case "现场检查":
				return 1
			default:
				return 0
			}
		}
		if priority(a.Action) != priority(b.Action) {
			return priority(a.Action) > priority(b.Action)
		}
		return a.From.After(b.From)
	})
	input.Total = len(input.Evidence)
	input.Evidence = input.Evidence[:min(input.Total, maxAIEvidence)]
	return input
}

func (input *aiInput) add(s series, f finding, abnormal bool, filters aiFilters) {
	algorithm := f.Algorithm
	if algorithm == "" {
		algorithm = "基线规则"
	}
	if (filters.Action != "" && filters.Action != f.Action) || (filters.Algorithm != "" && filters.Algorithm != algorithm) {
		return
	}
	if abnormal {
		input.Abnormal++
	}
	if s.Baseline.Upper == nil {
		input.NoBaseline++
	}
	p := s.Points[f.Peak]
	input.Evidence = append(input.Evidence, aiEvidence{
		Robot: s.Group.RobotID, StartID: s.Group.StartID, FinishID: s.Group.FinishID, Load: s.Group.Load,
		Category: s.Metric.Category, Subject: s.Group.Subject, Metric: s.Metric.Name, Unit: s.Metric.Unit, Value: p.Value, TaskID: p.ID,
		From: time.Unix(int64(s.Points[f.First].Start), 0).UTC(), To: time.Unix(int64(s.Points[f.Last].End), 0).UTC(),
		Samples: p.Samples, PairRate: p.Coverage, Median: s.Baseline.Median, HistoryP95: s.Baseline.P95, Upper: s.Baseline.Upper,
		History: s.Baseline.Count, HistoryDays: s.Baseline.Days, Type: f.Type, Action: f.Action, Algorithm: algorithm,
		Score: f.Score, ScoreLimit: f.Limit, Evaluation: s.Evaluation, PointComparison: s.PointComparison, abnormal: abnormal,
	})
}
