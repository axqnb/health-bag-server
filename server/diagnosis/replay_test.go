package diagnosis

import (
	"context"
	"math"
	"math/rand"
	"slices"
	"testing"

	"health-bag-server/model"
)

func TestPELTMatchesExactPartitioning(t *testing.T) {
	rng := rand.New(rand.NewSource(123))
	for n := 4; n <= 45; n++ {
		values := make([]float64, n)
		for i := range values {
			values[i] = float64(rng.Intn(8) + 2*(i/7))
		}
		for minSize := 1; minSize <= 4; minSize++ {
			penalty := float64(2 * minSize)
			got := pelt(context.Background(), values, minSize, penalty)
			want := exactPartitionCost(values, minSize, penalty)
			if cost := partitionCost(values, got, minSize, penalty); math.Abs(cost-want) > 1e-8 {
				t.Fatalf("n=%d minSize=%d：变化点 %v 的代价为 %g，最小代价为 %g", n, minSize, got, cost, want)
			}
		}
	}
	var step []float64
	for range 12 {
		step = append(step, 1)
	}
	for range 16 {
		step = append(step, 4)
	}
	if got := pelt(context.Background(), step, minChangeRun, 10); !slices.Equal(got, []int{12}) {
		t.Fatalf("阶跃变化应定位到第 13 个任务，实际边界 %v", got)
	}
}

func segmentCost(values []float64) float64 {
	center := mean(values)
	var cost float64
	for _, value := range values {
		cost += (value - center) * (value - center)
	}
	return cost
}

func exactPartitionCost(values []float64, minSize int, penalty float64) float64 {
	best := make([]float64, len(values)+1)
	best[0] = -penalty
	for end := 1; end <= len(values); end++ {
		best[end] = math.Inf(1)
		for start := 0; start <= end-minSize; start++ {
			best[end] = min(best[end], best[start]+penalty+segmentCost(values[start:end]))
		}
	}
	return best[len(values)]
}

func partitionCost(values []float64, changes []int, minSize int, penalty float64) float64 {
	total, start := 0.0, 0
	for _, end := range append(slices.Clone(changes), len(values)) {
		if end-start < minSize {
			return math.Inf(1)
		}
		total += segmentCost(values[start:end])
		start = end
	}
	return total + float64(len(changes))*penalty
}

func TestReplayFindsDriftBelowBaselineLimit(t *testing.T) {
	s := series{
		Metric:   metric{Floor: 3},
		Baseline: baseline{Median: model.Float(10), MAD: model.Float(0), Upper: model.Float(13)},
	}
	for i := range 32 {
		value := 10.0
		if i >= 12 {
			value = 11.35
		}
		s.Points = append(s.Points, point{Start: float64(i * 60), End: float64(i*60 + 45), Value: model.Float(value)})
	}
	drift, changes := compareSeries(context.Background(), &s, 0, 2000)
	if !drift || !changes {
		t.Fatal("评估窗口内的连续任务应满足回放条件")
	}
	found := map[string]bool{}
	for _, f := range s.Findings {
		found[f.Algorithm] = true
		if f.First < 12 || (f.Algorithm == "PELT" && f.First != 12) {
			t.Fatalf("异常位置与阶跃不符：%+v", f)
		}
	}
	for _, name := range []string{"EWMA", "CUSUM", "PELT"} {
		if !found[name] {
			t.Errorf("%s 未检出低于原基线上限的持续偏移", name)
		}
	}
}

func TestReplayDoesNotJoinAcrossMissingTasks(t *testing.T) {
	s := series{
		Metric:   metric{Floor: 3},
		Baseline: baseline{Median: model.Float(1), MAD: model.Float(0), Upper: model.Float(4)},
	}
	for i := range 9 {
		p := point{Start: float64(i * 60), End: float64(i*60 + 45), Value: model.Float(10)}
		if i == 4 {
			p.Value = nil
		}
		s.Points = append(s.Points, p)
	}
	if drift, changes := compareSeries(context.Background(), &s, 0, 600); drift || changes || len(s.Findings) != 0 {
		t.Fatal("缺失任务两侧均不足五个样本，不能拼接为有效序列")
	}
}

func TestIsolationScoresWithHistoricalCalibrationOnly(t *testing.T) {
	rng := rand.New(rand.NewSource(123))
	var tasks []forestTask
	for i := range minForestHistory {
		start := float64(i * 3000)
		features := make([]float64, 7)
		for j := range features {
			features[j] = 10 + rng.NormFloat64()
		}
		tasks = append(tasks, forestTask{point{ID: uint64(i + 1), Start: start, End: start + 60}, features})
	}
	from := float64(minForestHistory * 3000)
	current := forestTask{point{ID: 61, Start: from, End: from + 60}, []float64{100, 100, 100, 100, 100, 100, 100}}
	tasks = append(tasks, current)
	result, eligible := compareForest(group{}, tasks, from, from+120)
	if result == nil || !eligible || result.Baseline.Count != 20 || len(result.Findings) != 1 {
		t.Fatalf("期望 20 个历史校准样本和一个异常组合，实际 %+v", result)
	}
	if result.Points[0].Value != nil || result.Points[40].Value == nil || result.Findings[0].Peak != 60 {
		t.Fatal("训练集不能用于校准，异常任务应在评估期")
	}
	tasks[60].features = []float64{10, 10, 10, 10, 10, 10, 10}
	normal, _ := compareForest(group{}, tasks, from, from+120)
	if *result.Baseline.Upper != *normal.Baseline.Upper || len(normal.Findings) != 0 {
		t.Fatal("改变评估任务不应改变历史阈值，典型组合不应触发异常")
	}
	tasks[60].features = nil
	if skipped, current := compareForest(group{}, tasks, from, from+120); skipped != nil || !current {
		t.Fatal("缺少完整特征的评估组合应计入跳过")
	}
}
