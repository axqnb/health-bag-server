package diagnosis

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"health-bag-server/model"
)

func TestAISummaryHonorsFiltersAndPrioritizesFindings(t *testing.T) {
	scope := window{From: time.Unix(100, 0), To: time.Unix(200, 0), Days: 7}
	p := point{ID: 12, Start: 120, End: 125, Value: model.Float(12)}
	g := group{RobotID: 1, StartID: 8, FinishID: 9}
	row := series{Group: g, Points: []point{p}, Baseline: baseline{Upper: model.Float(10)}}
	results := reportResult{}
	for i := 0; i < maxAIEvidence+2; i++ {
		results.Series = append(results.Series, row)
	}
	escalated := row
	escalated.Findings = []finding{{Type: "连续高于基线", Action: "现场检查"}}
	results.Series = append(results.Series, escalated)
	other := row
	other.Group.RobotID = 2
	other.Findings = []finding{{Type: "连续高于基线", Action: "研发介入", Algorithm: "EWMA"}}
	results.Series = append(results.Series, other)

	input := summarizeForAI(results, scope, aiFilters{Robot: "1", Path: "8 → 9"})
	if input.Total != maxAIEvidence+3 || input.Abnormal != 1 || len(input.Evidence) != maxAIEvidence ||
		input.Evidence[0].Action != "现场检查" || input.Evidence[0].TaskID != 12 {
		t.Fatalf("摘要没有正确筛选、限量或优先纳入异常：数量 %d，异常 %d", input.Total, input.Abnormal)
	}
	input = summarizeForAI(results, scope, aiFilters{Algorithm: "EWMA", Action: "研发介入", OnlyAnomalies: true})
	if input.Total != 1 || input.Evidence[0].Robot != 2 {
		t.Fatalf("算法和处置筛选结果错误：%+v", input)
	}
	input = summarizeForAI(results, scope, aiFilters{Robot: "1", Path: "9 → 8"})
	if input.Total != 0 {
		t.Fatal("反向路径不应命中")
	}
}

func TestClaudeStructuredReportAndAuthenticationError(t *testing.T) {
	response := `{"type":"result","subtype":"success","structured_output":{
		"summary":"  概况  ","findings":["要点一","","要点二","要点三","要点四"],"actions":[],"limitations":"样本有限"}}`
	report, err := parseClaudeOutput([]byte(response), "", nil)
	if err != nil || report.Summary != "概况" || len(report.Findings) != 3 || report.Actions == nil {
		t.Fatalf("结构化报告解析失败：%+v，错误 %v", report, err)
	}
	if _, err := parseClaudeOutput([]byte(`{"type":"result","is_error":true,"result":"Not logged in · Please run /login"}`), "", errors.New("exit")); err == nil ||
		!strings.Contains(err.Error(), "认证失败") {
		t.Fatalf("认证失败应显示明确提示，实际 %v", err)
	}
	if _, err := parseClaudeOutput([]byte(`{"type":"result","subtype":"success","result":"普通文本"}`), "", nil); err == nil {
		t.Fatal("未返回结构化内容时应显示失败")
	}
}

func TestAIEndpointRejectsInvalidRequestBeforeAnalysis(t *testing.T) {
	const host = "127.0.0.1:8090"
	h := handler(nil, host, &Frontend{})
	for _, tc := range []struct {
		media, body string
		status      int
	}{
		{"text/plain", "{}", http.StatusUnsupportedMediaType},
		{"application/json", "null", http.StatusBadRequest},
		{"application/json", `{"prompt":"任意提示词"}`, http.StatusBadRequest},
		{"application/json", "{} {}", http.StatusBadRequest},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "http://"+host+"/api/diagnosis/ai", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", tc.media)
		h.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("内容类型 %q、内容 %q：HTTP %d，预期 %d", tc.media, tc.body, rec.Code, tc.status)
		}
	}
}
