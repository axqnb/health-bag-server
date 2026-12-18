package diagnosis

import (
	"context"
	"fmt"
	"math"

	"health-bag-server/model"
)

const (
	replayGap      = 24 * 3600
	minDriftRun    = 5
	minChangeRun   = 8
	ewmaWeight     = 0.2
	cusumAllowance = 0.5
	cusumLimit     = 5.0
)

type algorithmCoverage struct {
	Algorithm string `json:"algorithm"`
	Evaluated int    `json:"evaluated"`
	Skipped   int    `json:"skipped"`
}

func (c *algorithmCoverage) record(evaluated bool) {
	if evaluated {
		c.Evaluated++
	} else {
		c.Skipped++
	}
}

func compareAlgorithms(ctx context.Context, rows []series, groups map[group][]forestTask, from, to float64) ([]series, []algorithmCoverage) {
	coverage := []algorithmCoverage{{Algorithm: "EWMA"}, {Algorithm: "CUSUM"}, {Algorithm: "PELT"}, {Algorithm: "Isolation Forest"}}
	for i := range rows {
		if ctx.Err() != nil {
			return rows, coverage
		}
		drift, changes := compareSeries(ctx, &rows[i], from, to)
		coverage[0].record(drift)
		coverage[1].record(drift)
		coverage[2].record(changes)
	}
	for g, tasks := range groups {
		if ctx.Err() != nil {
			return rows, coverage
		}
		result, current := compareForest(g, tasks, from, to)
		if current {
			coverage[3].record(result != nil)
		}
		if result != nil {
			rows = append(rows, *result)
		}
	}
	return rows, coverage
}

func inReplay(p point, from, to float64) bool {
	return p.Start >= from && p.Start < to
}

func eligibleValue(p point, from, to float64) bool {
	return inReplay(p, from, to) && p.Value != nil && model.Finite(*p.Value)
}

func compareSeries(ctx context.Context, s *series, from, to float64) (drift, changes bool) {
	if s.Baseline.Upper == nil {
		return false, false
	}
	center := *s.Baseline.Median
	scale := max(1.4826*(*s.Baseline.MAD), s.Metric.Floor/3)
	if scale == 0 {
		scale = (*s.Baseline.P95 - center) / 3
	}
	if scale <= 0 {
		return false, false
	}
	for first := 0; first < len(s.Points); {
		if ctx.Err() != nil {
			return drift, changes
		}
		if !eligibleValue(s.Points[first], from, to) {
			first++
			continue
		}
		end := first + 1
		for end < len(s.Points) && eligibleValue(s.Points[end], from, to) &&
			s.Points[end].Start-s.Points[end-1].End <= replayGap {
			end++
		}
		if end-first >= minDriftRun {
			values := make([]float64, end-first)
			for i, p := range s.Points[first:end] {
				values[i] = (*p.Value - center) / scale
			}
			addDrift(s, first, values)
			drift = true
			if len(values) >= 2*minChangeRun {
				addChanges(ctx, s, first, values)
				changes = true
			}
		}
		first = end
	}
	return drift, changes
}

type replaySignal struct{ score, limit float64 }

func addDrift(s *series, offset int, values []float64) {
	ewma := make([]replaySignal, len(values))
	cusum := make([]replaySignal, len(values))
	var smoothed, cumulative float64
	for i, value := range values {
		smoothed = ewmaWeight*value + (1-ewmaWeight)*smoothed
		weight := 1 - math.Pow(1-ewmaWeight, 2*float64(i+1))
		ewma[i] = replaySignal{smoothed, 3 * math.Sqrt(ewmaWeight/(2-ewmaWeight)*weight)}
		cumulative = max(0, cumulative+value-cusumAllowance)
		cusum[i] = replaySignal{cumulative, cusumLimit}
	}
	addDriftFindings(s, offset, "EWMA", ewma, "近期任务的指标加权值偏高，请复核车辆工况和采样质量。")
	addDriftFindings(s, offset, "CUSUM", cusum, "指标的正向偏差累积超过阈值，请核对上移是否持续。")
}

func addDriftFindings(s *series, offset int, algorithm string, signals []replaySignal, reason string) {
	for i := minDriftRun - 1; i < len(signals); {
		if signals[i].score <= signals[i].limit {
			i++
			continue
		}
		end, peak := i+1, i
		for end < len(signals) && signals[end].score > signals[end].limit {
			if signals[end].score-signals[end].limit > signals[peak].score-signals[peak].limit {
				peak = end
			}
			end++
		}
		s.Findings = append(s.Findings, finding{
			Type: "上移信号", Action: "继续观察", Reason: reason, Algorithm: algorithm,
			First: offset + i, Last: offset + end - 1, Peak: offset + peak,
			Score: model.Float(signals[peak].score), Limit: model.Float(signals[peak].limit),
		})
		i = end
	}
}

func addChanges(ctx context.Context, s *series, offset int, values []float64) {
	penalty := 3 * math.Log(float64(len(values)))
	boundaries := pelt(ctx, values, minChangeRun, penalty)
	if len(boundaries) == 0 {
		return
	}
	before := 0
	for i, start := range boundaries {
		end := len(values)
		if i+1 < len(boundaries) {
			end = boundaries[i+1]
		}
		delta := mean(values[start:end]) - mean(values[before:start])
		before = start
		if delta <= 0 {
			continue
		}
		index := offset + start
		s.Findings = append(s.Findings, finding{
			Type: "均值上移变化点", Action: "继续观察", Algorithm: "PELT",
			Reason: fmt.Sprintf("回放估计此任务起均值上移 %.2f 个基线尺度，请核对变化前后的工况。", delta),
			First:  index, Last: index, Peak: index,
		})
	}
}

func mean(values []float64) float64 {
	var sum float64
	for _, value := range values {
		sum += value
	}
	return sum / float64(len(values))
}

// pelt 使用分段残差平方和与固定惩罚，返回每个新段的首个任务下标。
func pelt(ctx context.Context, values []float64, minSize int, penalty float64) []int {
	n := len(values)
	sum, squares := make([]float64, n+1), make([]float64, n+1)
	cost, previous := make([]float64, n+1), make([]int, n+1)
	cost[0] = -penalty
	for i, value := range values {
		sum[i+1] = sum[i] + value
		squares[i+1] = squares[i] + value*value
		cost[i+1] = math.Inf(1)
	}

	type candidate struct{ start, removeAt int }
	candidates := make([]candidate, 0, n)
	for end := minSize; end <= n; end++ {
		if ctx.Err() != nil {
			return nil
		}
		start := end - minSize
		if !math.IsInf(cost[start], 1) {
			candidates = append(candidates, candidate{start, n + 1})
		}
		active := candidates[:0]
		for _, c := range candidates {
			if end < c.removeAt {
				active = append(active, c)
			}
		}
		candidates = active
		combined := func(start int) float64 {
			total := sum[end] - sum[start]
			sse := max(0, squares[end]-squares[start]-total*total/float64(end-start))
			return cost[start] + sse
		}
		for _, c := range candidates {
			if total := combined(c.start) + penalty; total < cost[end] {
				cost[end], previous[end] = total, c.start
			}
		}
		// 新边界形成长度足够的后段后，才能淘汰被它支配的候选边界。
		for i, c := range candidates {
			if combined(c.start) >= cost[end] {
				candidates[i].removeAt = min(c.removeAt, end+minSize)
			}
		}
	}
	var boundaries []int
	for end := previous[n]; end > 0; end = previous[end] {
		boundaries = append(boundaries, end)
	}
	for i, j := 0, len(boundaries)-1; i < j; i, j = i+1, j-1 {
		boundaries[i], boundaries[j] = boundaries[j], boundaries[i]
	}
	return boundaries
}
