package diagnosis

import (
	"encoding/json"
	"math"
	"math/rand"
	"sort"

	"health-bag-server/model"
)

const (
	minForestHistory = 60
	forestTrees      = 64
	forestSampleSize = 128
)

type forestTask struct {
	point
	features []float64
}

func addForestTask(groups map[group][]forestTask, items []observation) {
	type featuresForTask struct {
		group
		point
		configs []string
		values  []float64
	}
	sets := make(map[string]*featuresForTask, 2)
	for _, item := range items {
		if item.forest == "" {
			continue
		}
		set := sets[item.forest]
		if set == nil {
			set = &featuresForTask{group: item.group, point: item.point}
			sets[item.forest] = set
		}
		set.configs = append(set.configs, item.group.MetricConfig)
		if item.point.Value != nil && model.Finite(*item.point.Value) {
			set.values = append(set.values, *item.point.Value)
		}
	}
	for name, set := range sets {
		g, p := set.group, set.point
		g.MetricName = name
		config, _ := json.Marshal(set.configs)
		g.MetricConfig = string(config)
		p.Value, p.Coverage, p.Samples, p.Status = nil, nil, int64(len(set.values)), "特征缺失"
		if len(set.values) == len(set.configs) {
			p.Status = "特征完整"
		} else {
			set.values = nil
		}
		groups[g] = append(groups[g], forestTask{p, set.values})
	}
}

func compareForest(g group, tasks []forestTask, from, to float64) (*series, bool) {
	var history []forestTask
	days := make(map[int64]bool)
	var current, complete bool
	for _, task := range tasks {
		if inReplay(task.point, from, to) {
			current = true
			complete = complete || task.features != nil
		} else if task.Start < from && task.End <= from && task.features != nil {
			history = append(history, task)
			days[int64(task.Start)/86400] = true
		}
	}
	if !complete || len(history) < minForestHistory || len(days) < 2 {
		return nil, current
	}
	// 按时间留出较新的历史任务校准阈值，评估期任务不参与训练或校准。
	trainCount := len(history) * 2 / 3
	training := make([][]float64, trainCount)
	for i := range training {
		training[i] = history[i].features
	}
	if len(splittableFeatures(training)) < 2 {
		return nil, current
	}
	forest := fitForest(training)
	calibration := make([]float64, 0, len(history)-trainCount)
	calibrationScores := make(map[uint64]float64, len(history)-trainCount)
	clear(days)
	for _, task := range history[trainCount:] {
		score := forest.score(task.features)
		calibration = append(calibration, score)
		calibrationScores[task.ID] = score
		days[int64(task.Start)/86400] = true
	}
	sort.Float64s(calibration)
	median, p95 := quantile(calibration, 0.5), quantile(calibration, 0.95)
	deviations := make([]float64, len(calibration))
	for i, score := range calibration {
		deviations[i] = math.Abs(score - median)
	}
	sort.Float64s(deviations)
	mad, upper := quantile(deviations, 0.5), max(p95, 0.5)
	category := "任务综合指标"
	findingType := "任务指标组合异常"
	reason := "该任务的七项指标组合在同工况历史中较少见，请结合各单项指标核对异常来源。"
	if g.MetricName == twistingForest {
		category = categoryTwisting
		findingType = "扭动指标组合异常"
		reason = "该任务的扭动指标组合偏离同工况历史，请核对频谱、事件统计和里程计。"
	}
	result := &series{
		Group: g, Metric: metric{Name: g.MetricName, Unit: "分", Category: category},
		Baseline: baseline{len(calibration), len(days), &median, &mad, &p95, &upper},
		Points:   make([]point, 0, len(tasks)), Findings: []finding{}, Algorithm: "Isolation Forest",
	}
	for _, task := range tasks {
		p := task.point
		if score, ok := calibrationScores[p.ID]; ok {
			p.Value, p.Status = model.Float(score), "历史校准"
		} else if task.features != nil && inReplay(p, from, to) {
			score := forest.score(task.features)
			p.Value, p.Status = model.Float(score), "已评分"
			if score > upper {
				i := len(result.Points)
				result.Findings = append(result.Findings, finding{
					Type: findingType, Action: "继续观察", Algorithm: "Isolation Forest",
					Reason: reason,
					First:  i, Last: i, Peak: i, Score: p.Value, Limit: &upper,
				})
			}
		} else if task.features != nil && p.End <= from {
			p.Status = "历史训练"
		}
		result.Points = append(result.Points, p)
	}
	return result, current
}

type featureRange struct {
	column    int
	low, high float64
}

func splittableFeatures(rows [][]float64) []featureRange {
	var ranges []featureRange
	for column, low := range rows[0] {
		high := low
		for _, row := range rows[1:] {
			low, high = min(low, row[column]), max(high, row[column])
		}
		if low < high {
			ranges = append(ranges, featureRange{column, low, high})
		}
	}
	return ranges
}

type isolationNode struct {
	left, right *isolationNode
	column      int
	split       float64
	size        int
}

func isolate(rng *rand.Rand, rows [][]float64, depth int) *isolationNode {
	if len(rows) <= 1 || depth == 0 {
		return &isolationNode{size: len(rows)}
	}
	ranges := splittableFeatures(rows)
	if len(ranges) == 0 {
		return &isolationNode{size: len(rows)}
	}
	f := ranges[rng.Intn(len(ranges))]
	cut := min(f.high, max(math.Nextafter(f.low, f.high), f.low+(f.high-f.low)*rng.Float64()))
	left, right := make([][]float64, 0, len(rows)), make([][]float64, 0, len(rows))
	for _, row := range rows {
		if row[f.column] < cut {
			left = append(left, row)
		} else {
			right = append(right, row)
		}
	}
	return &isolationNode{isolate(rng, left, depth-1), isolate(rng, right, depth-1), f.column, cut, len(rows)}
}

type isolationForest struct {
	trees       []*isolationNode
	pathLengths []float64
}

func fitForest(rows [][]float64) isolationForest {
	sampleSize := min(forestSampleSize, len(rows))
	f := isolationForest{make([]*isolationNode, forestTrees), make([]float64, sampleSize+1)}
	var harmonic float64
	for i := 2; i <= sampleSize; i++ {
		harmonic += 1 / float64(i-1)
		f.pathLengths[i] = 2*harmonic - 2*float64(i-1)/float64(i)
	}
	// 固定随机种子，保证同一批历史任务重复回放时结果一致。
	rng := rand.New(rand.NewSource(42))
	depth := int(math.Ceil(math.Log2(float64(sampleSize))))
	for i := range f.trees {
		sample := make([][]float64, sampleSize)
		indices := rng.Perm(len(rows))
		for j := range sample {
			sample[j] = rows[indices[j]]
		}
		f.trees[i] = isolate(rng, sample, depth)
	}
	return f
}

func (f isolationForest) score(row []float64) float64 {
	var total float64
	for _, node := range f.trees {
		depth := 0
		for node.left != nil {
			if row[node.column] < node.split {
				node = node.left
			} else {
				node = node.right
			}
			depth++
		}
		total += float64(depth) + f.pathLengths[node.size]
	}
	return math.Exp2(-total / float64(len(f.trees)) / f.pathLengths[len(f.pathLengths)-1])
}
