package diagnosis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

const aiPrompt = `你在离线诊断页面撰写 AGV 运维摘要。标准输入仅包含系统按筛选条件生成的统计摘要。
只依据这些数据写简体中文报告。summary 用一两句概括现象及重点。findings 最多三条，每条引用能核对的车辆、路径、指标、数值或任务 ID。actions 最多三条，给出最直接的复核顺序。limitations 用一句话说明基线、证据覆盖或抽样限制。到点上报值可能包含自学习补偿量，不能据此判定实测到点精度。
区分已观测异常和可能解释。基线不足时不要推断正常，未找到异常只表示当前输入未显示异常。若总结果数大于提供的条数，说明只读了优先摘要。试验算法覆盖是整个日期范围的统计，在本次车辆和路径筛选之前计算。不要将综合分数当作故障概率，不要断定根因，也不要输出车辆控制命令。全文尽量在 350 个汉字内，使用纯文本。`

const aiSchema = `{"type":"object","additionalProperties":false,"required":["summary","findings","actions","limitations"],"properties":{"summary":{"type":"string"},"findings":{"type":"array","items":{"type":"string"}},"actions":{"type":"array","items":{"type":"string"}},"limitations":{"type":"string"}}}`

var errClaudeUnavailable = errors.New("找不到 Claude CLI。请将 Claude Code 加入运行后端的用户 PATH，或设置 HEALTH_BAG_CLAUDE_PATH 指向可执行文件")

type aiReport struct {
	Summary     string   `json:"summary"`
	Findings    []string `json:"findings"`
	Actions     []string `json:"actions"`
	Limitations string   `json:"limitations"`
}

func claudeCommand(ctx context.Context, args ...string) (*exec.Cmd, error) {
	if custom := os.Getenv("HEALTH_BAG_CLAUDE_PATH"); custom != "" {
		if !filepath.IsAbs(custom) || (runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(custom), ".exe")) {
			return nil, errors.New("HEALTH_BAG_CLAUDE_PATH 须为 Claude 可执行文件的绝对路径，Windows 请使用 .exe")
		}
		if path, err := exec.LookPath(custom); err == nil {
			return exec.CommandContext(ctx, path, args...), nil
		}
		return nil, errClaudeUnavailable
	}
	if runtime.GOOS != "windows" {
		if path, err := exec.LookPath("claude"); err == nil {
			return exec.CommandContext(ctx, path, args...), nil
		}
		return nil, errClaudeUnavailable
	}
	if path, err := exec.LookPath("claude.exe"); err == nil {
		return exec.CommandContext(ctx, path, args...), nil
	}
	if shim, err := exec.LookPath("claude.cmd"); err == nil {
		// 直接运行 npm 安装的入口，避免通过批处理解释参数。
		pkg := filepath.Join(filepath.Dir(shim), "node_modules", "@anthropic-ai", "claude-code")
		if path, err := exec.LookPath(filepath.Join(pkg, "bin", "claude.exe")); err == nil {
			return exec.CommandContext(ctx, path, args...), nil
		}
		if info, err := os.Stat(filepath.Join(pkg, "cli.js")); err == nil && info.Mode().IsRegular() {
			node, err := exec.LookPath("node.exe")
			if err == nil {
				return exec.CommandContext(ctx, node, append([]string{filepath.Join(pkg, "cli.js")}, args...)...), nil
			}
		}
	}
	return nil, errClaudeUnavailable
}

type cappedCLIOutput struct {
	buffer    bytes.Buffer
	max       int
	truncated bool
}

func (b *cappedCLIOutput) Write(p []byte) (int, error) {
	n := min(len(p), b.max-b.buffer.Len())
	_, _ = b.buffer.Write(p[:n])
	b.truncated = b.truncated || n < len(p)
	return len(p), nil
}

func runClaude(ctx context.Context, input aiInput) (aiReport, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return aiReport{}, errors.New("无法生成 Claude 分析摘要")
	}
	cmd, err := claudeCommand(ctx,
		"-p", "--output-format", "json", "--json-schema", aiSchema,
		"--tools", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--disallowedTools", "mcp__*",
		"--setting-sources", "user", "--settings", `{"disableAllHooks":true}`, "--disable-slash-commands",
		"--no-chrome", "--no-session-persistence", "--permission-mode", "dontAsk", "--max-turns", "3",
		"--append-system-prompt", aiPrompt,
	)
	if err != nil {
		return aiReport{}, err
	}
	work, err := os.MkdirTemp("", "health-bag-claude-")
	if err != nil {
		return aiReport{}, errors.New("无法创建 Claude 临时工作目录")
	}
	defer os.Remove(work)
	cmd.Dir = work
	cmd.Env = append(cmd.Environ(), "CLAUDE_CODE_SKIP_PROMPT_HISTORY=1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1")
	cmd.Stdin = bytes.NewReader(payload)
	stdout, stderr := &cappedCLIOutput{max: 128 << 10}, &cappedCLIOutput{max: 16 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	if ctx.Err() != nil {
		return aiReport{}, ctx.Err()
	}
	if stdout.truncated {
		return aiReport{}, errors.New("Claude 返回内容过长，请重试")
	}
	return parseClaudeOutput(stdout.buffer.Bytes(), stderr.buffer.String(), err)
}

func parseClaudeOutput(data []byte, stderr string, runErr error) (aiReport, error) {
	var response struct {
		Type       string   `json:"type"`
		Subtype    string   `json:"subtype"`
		IsError    bool     `json:"is_error"`
		Result     string   `json:"result"`
		Errors     []string `json:"errors"`
		Structured aiReport `json:"structured_output"`
	}
	parseErr := json.Unmarshal(data, &response)
	if runErr != nil || response.IsError {
		message := strings.ToLower(strings.Join([]string{response.Result, strings.Join(response.Errors, " "), stderr, string(data)}, " "))
		switch {
		case strings.Contains(message, "not logged in"), strings.Contains(message, "please run /login"),
			strings.Contains(message, "authentication"), strings.Contains(message, "invalid api key"), strings.Contains(message, "oauth token"):
			return aiReport{}, errors.New("Claude CLI 认证失败。请用运行后端的同一用户在终端重新登录 Claude Code")
		case strings.Contains(message, "rate limit"), strings.Contains(message, "usage limit"),
			strings.Contains(message, "credit balance"), strings.Contains(message, "hit your limit"), strings.Contains(message, "quota"):
			return aiReport{}, errors.New("Claude 当前触及额度或使用限制，请检查账号状态或稍后重试")
		case strings.Contains(message, "unknown option"):
			return aiReport{}, errors.New("当前 Claude CLI 版本不支持所需参数，请更新 Claude Code 后重试")
		}
		return aiReport{}, errors.New("Claude CLI 调用失败，请在终端检查 Claude 的登录状态和网络连接")
	}
	report := response.Structured
	report.Summary = strings.TrimSpace(report.Summary)
	report.Limitations = strings.TrimSpace(report.Limitations)
	if parseErr != nil || response.Type != "result" || response.Subtype != "success" ||
		report.Summary == "" || report.Limitations == "" || report.Findings == nil || report.Actions == nil ||
		utf8.RuneCountInString(report.Summary) > 450 || utf8.RuneCountInString(report.Limitations) > 350 {
		return aiReport{}, errors.New("Claude 未返回有效的简洁报告，请重试")
	}
	report.Findings = conciseList(report.Findings)
	report.Actions = conciseList(report.Actions)
	return report, nil
}

func conciseList(items []string) []string {
	short := make([]string, 0, min(len(items), 3))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item != "" && utf8.RuneCountInString(item) <= 350 {
			short = append(short, item)
			if len(short) == 3 {
				break
			}
		}
	}
	return short
}
