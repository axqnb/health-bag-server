package diagnosis

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"time"

	"gorm.io/gorm"
	"health-bag-server/config"
	"health-bag-server/model"
)

const (
	ruleVersion = "1"
	minHistory  = 10
	minPairs    = 30
	minCoverage = 0.8
	maxTasks    = 20000
)

type metric struct {
	Name  string  `json:"name"`
	Unit  string  `json:"unit"`
	Floor float64 `json:"-"`
}

type group struct {
	RobotID      int64  `json:"robotId"`
	Map          string `json:"map"`
	Load         string `json:"load"`
	StartID      uint32 `json:"startId"`
	FinishID     uint32 `json:"finishId"`
	Version      string `json:"version"`
	MetricName   string `json:"-"`
	MetricConfig string `json:"-"`
}

type point struct {
	ID       uint64   `json:"id"`
	Key      string   `json:"key"`
	Start    float64  `json:"start"`
	End      float64  `json:"end"`
	Value    *float64 `json:"value"`
	Samples  int64    `json:"samples"`
	Coverage *float64 `json:"coverage,omitempty"`
	Status   string   `json:"status"`
}

type baseline struct {
	Count  int      `json:"count"`
	Days   int      `json:"days"`
	Median *float64 `json:"median"`
	MAD    *float64 `json:"mad"`
	P95    *float64 `json:"p95"`
	Upper  *float64 `json:"upper"`
}

type finding struct {
	Type      string   `json:"type"`
	Action    string   `json:"action"`
	Reason    string   `json:"reason"`
	First     int      `json:"first"`
	Last      int      `json:"last"`
	Peak      int      `json:"peak"`
	Algorithm string   `json:"algorithm,omitempty"`
	Score     *float64 `json:"score,omitempty"`
	Limit     *float64 `json:"limit,omitempty"`
}

type series struct {
	Group     group     `json:"group"`
	Metric    metric    `json:"metric"`
	Baseline  baseline  `json:"baseline"`
	Points    []point   `json:"points"`
	Findings  []finding `json:"findings"`
	Algorithm string    `json:"algorithm,omitempty"`
}

type observation struct {
	group  group
	metric metric
	point  point
}

type window struct {
	From, To time.Time
	Days     int
	Replay   bool
}

type reportResult struct {
	Series []series            `json:"series"`
	Replay []algorithmCoverage `json:"replay,omitempty"`
}

func readReport(ctx context.Context, db *gorm.DB, w window) (reportResult, error) {
	db = db.WithContext(ctx)
	historyStart := w.From.AddDate(0, 0, -w.Days)
	var tasks []model.Task
	err := db.Select("id", "task_key", "robot_id", "map_name", "is_loading", "start_id", "finish_id",
		"start_timestamp", "end_timestamp", "analysis_version", "quality").
		Where("start_timestamp >= ? AND start_timestamp < ?", historyStart.Unix(), w.To.Unix()).
		Order("start_timestamp, id").Limit(maxTasks + 1).Find(&tasks).Error
	if err != nil {
		return reportResult{}, err
	}
	if len(tasks) > maxTasks {
		return reportResult{}, errTooManyTasks
	}

	buckets := make(map[group]*series)
	forestGroups := make(map[group][]forestTask)
	for offset := 0; offset < len(tasks); offset += 1000 {
		batch := tasks[offset:min(offset+1000, len(tasks))]
		ids := make([]uint64, 0, len(batch))
		for _, task := range batch {
			ids = append(ids, task.ID)
		}
		var process []model.ProcessControl
		var tracking []model.ActuatorTracking
		if err := db.Where("task_id IN ?", ids).Find(&process).Error; err != nil {
			return reportResult{}, err
		}
		if err := db.Where("task_id IN ? AND channel IN ?", ids, []string{"front_wheel_speed", "rear_wheel_speed"}).Find(&tracking).Error; err != nil {
			return reportResult{}, err
		}
		controls := make(map[uint64]model.ProcessControl, len(process))
		for _, row := range process {
			controls[row.TaskID] = row
		}
		wheels := make(map[uint64]map[string]model.ActuatorTracking)
		for _, row := range tracking {
			if wheels[row.TaskID] == nil {
				wheels[row.TaskID] = make(map[string]model.ActuatorTracking)
			}
			wheels[row.TaskID][row.Channel] = row
		}
		for _, task := range batch {
			items := observations(task, controls[task.ID], wheels[task.ID])
			if w.Replay && len(items) > 0 {
				addForestTask(forestGroups, items)
			}
			for _, item := range items {
				s := buckets[item.group]
				if s == nil {
					s = &series{Group: item.group, Metric: item.metric, Findings: []finding{}}
					buckets[item.group] = s
				}
				s.Points = append(s.Points, item.point)
			}
		}
	}
	result := make([]series, 0, len(buckets))
	from, to := float64(w.From.Unix()), float64(w.To.Unix())
	for _, s := range buckets {
		if diagnose(s, from, to) {
			result = append(result, *s)
		}
	}
	reviewFleet(result)
	var coverage []algorithmCoverage
	if w.Replay {
		result, coverage = compareAlgorithms(ctx, result, forestGroups, from, to)
		if err := ctx.Err(); err != nil {
			return reportResult{}, err
		}
	}
	sort.Slice(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if a.Group.RobotID != b.Group.RobotID {
			return a.Group.RobotID < b.Group.RobotID
		}
		if a.Group.StartID != b.Group.StartID {
			return a.Group.StartID < b.Group.StartID
		}
		if a.Group.FinishID != b.Group.FinishID {
			return a.Group.FinishID < b.Group.FinishID
		}
		if a.Metric.Name != b.Metric.Name {
			return a.Metric.Name < b.Metric.Name
		}
		return fmt.Sprint(a.Group) < fmt.Sprint(b.Group)
	})
	return reportResult{Series: result, Replay: coverage}, nil
}

func observations(task model.Task, process model.ProcessControl, wheels map[string]model.ActuatorTracking) []observation {
	start, startErr := model.SecondsToNS(json.Number(task.StartTimestamp))
	end, endErr := model.SecondsToNS(json.Number(task.EndTimestamp))
	if startErr != nil || endErr != nil || start >= end {
		return nil
	}
	p := point{ID: task.ID, Key: task.TaskKey, Start: float64(start) / 1e9, End: float64(end) / 1e9}
	g := group{RobotID: task.RobotID, StartID: task.StartID, FinishID: task.FinishID, Version: task.AnalysisVersion}
	if task.MapName != nil {
		g.Map = *task.MapName
	}
	if task.IsLoading != nil {
		g.Load = "空载"
		if *task.IsLoading {
			g.Load = "带载"
		}
	}
	var items []observation
	add := func(name, unit string, floor float64, p point, metricConfig string) {
		g.MetricName, g.MetricConfig = name, metricConfig
		items = append(items, observation{g, metric{name, unit, floor}, p})
	}
	control := p
	control.Status, control.Samples = process.Status, process.SampleCount
	if control.Status == "ok" && control.Samples >= 30 && process.LinearError.P95 != nil {
		control.Value = model.Float(*process.LinearError.P95 * 1000)
	}
	add("横向绝对误差 P95", "mm", 1, control, "")
	jump := control
	jump.Value = nil
	if control.Value != nil && process.JumpCount != nil {
		jump.Value = model.Float(float64(*process.JumpCount) * 60 / (p.End - p.Start))
	}
	add("定位跳动率", "次/任务分钟", 1, jump, "")
	var quality struct {
		Analysis config.Analysis `json:"analysis_config"`
	}
	// 历史任务按入库时的轮速分析参数分组。
	_ = json.Unmarshal([]byte(task.Quality), &quality)
	exceed := control
	exceed.Value = nil
	if control.Value != nil {
		exceed.Value = model.Float(100 * float64(process.LateralExceedCount) / float64(control.Samples))
	}
	// 超限样本率只比较采用相同超限阈值的任务。
	add("横向误差超限样本率", "%", 1, exceed, fmt.Sprint(quality.Analysis.LateralThreshold))
	settings, _ := json.Marshal(quality.Analysis.Tracking)
	for i, channel := range []string{"front_wheel_speed", "rear_wheel_speed"} {
		row := wheels[channel]
		wheel := p
		wheel.Status, wheel.Samples = row.Status, row.SampleCount
		total := row.SampleCount + row.UnmatchedCount
		if total > 0 {
			coverage := float64(row.SampleCount) / float64(total)
			wheel.Coverage = &coverage
			if (row.Status == "ok" || row.Status == "partial") && row.SampleCount >= minPairs && coverage >= minCoverage {
				wheel.Value = row.SpeedError.P95
			}
		}
		name := []string{"前轮", "后轮"}[i]
		add(name+"轮速跟踪误差 P95", "m/s", 0.01, wheel, string(settings))
		if wheel.Value != nil {
			wheel.Value = row.SpeedError.Mean
		}
		add(name+"轮速跟踪误差 MAE", "m/s", 0.01, wheel, string(settings))
	}
	return items
}

func diagnose(s *series, from, to float64) bool {
	history := make([]float64, 0)
	days := make(map[int64]bool)
	current := false
	for _, p := range s.Points {
		if p.Start >= from {
			current = current || p.Start < to && p.Value != nil
		} else if p.End <= from && p.Value != nil {
			history = append(history, *p.Value)
			days[int64(p.Start)/86400] = true
		}
	}
	if !current {
		return false
	}
	s.Baseline = baseline{Count: len(history), Days: len(days)}
	if len(history) > 0 {
		sort.Float64s(history)
		median := quantile(history, 0.5)
		deviations := make([]float64, len(history))
		for i, x := range history {
			deviations[i] = math.Abs(x - median)
		}
		sort.Float64s(deviations)
		mad, p95 := quantile(deviations, 0.5), quantile(history, 0.95)
		s.Baseline.Median, s.Baseline.MAD, s.Baseline.P95 = &median, &mad, &p95
		if len(history) >= minHistory && len(days) >= 2 {
			upper := max(p95, median+max(3*1.4826*mad, s.Metric.Floor))
			s.Baseline.Upper = &upper
		}
	}
	if s.Baseline.Upper == nil {
		return true
	}
	for i := 0; i < len(s.Points); i++ {
		p := s.Points[i]
		if p.Start < from || p.Start >= to || p.Value == nil || *p.Value <= *s.Baseline.Upper {
			continue
		}
		last, peak := i, i
		for last+1 < len(s.Points) {
			next := s.Points[last+1]
			if next.Start >= to || next.Value == nil || *next.Value <= *s.Baseline.Upper ||
				next.Start-s.Points[last].End > 24*3600 {
				break
			}
			last++
			if *next.Value > *s.Points[peak].Value {
				peak = last
			}
		}
		f := finding{Type: "单次高于基线", Action: "继续观察", First: i, Last: last, Peak: peak,
			Reason: "核对任务工况和采样质量，观察同路径是否复现。"}
		if last > i {
			f.Type = "连续高于基线"
		}
		if last-i >= 2 {
			f.Action = "现场检查"
			f.Reason = "复查同车其他路径及同路径其他车辆。轮速异常检查反馈链路和轮组，横向误差或跳动异常检查地面、地图和定位日志。"
		}
		s.Findings = append(s.Findings, f)
		i = last
	}
	return true
}

func reviewFleet(rows []series) {
	type cohort struct {
		Map, Load, Metric, Config, Version string
		StartID, FinishID                  uint32
	}
	type candidate struct{ seriesIndex, findingIndex int }
	groups := make(map[cohort][]candidate)
	for si, s := range rows {
		g := s.Group
		if g.Map == "" || g.Load == "" {
			continue
		}
		key := cohort{g.Map, g.Load, g.MetricName, g.MetricConfig, g.Version, g.StartID, g.FinishID}
		for fi, f := range s.Findings {
			if f.Last-f.First >= 2 {
				groups[key] = append(groups[key], candidate{si, fi})
			}
		}
	}
	for _, candidates := range groups {
		sort.Slice(candidates, func(i, j int) bool {
			a, b := candidates[i], candidates[j]
			return rows[a.seriesIndex].Points[rows[a.seriesIndex].Findings[a.findingIndex].First].Start <
				rows[b.seriesIndex].Points[rows[b.seriesIndex].Findings[b.findingIndex].First].Start
		})
		for i, a := range candidates {
			s := &rows[a.seriesIndex]
			f := &s.Findings[a.findingIndex]
			for _, b := range candidates[i+1:] {
				peer := &rows[b.seriesIndex]
				match := &peer.Findings[b.findingIndex]
				if peer.Points[match.First].Start > s.Points[f.Last].End {
					break
				}
				if s.Group.RobotID == peer.Group.RobotID {
					continue
				}
				for _, correlated := range []*finding{f, match} {
					correlated.Action = "研发介入"
					correlated.Reason = "同地图、同载荷、同有向路径的多辆车在重叠时段连续偏离各自基线。结合场地复核，并请研发比对共同的定位、控制链路和软件配置。"
				}
			}
		}
	}
}

func quantile(sorted []float64, q float64) float64 {
	pos := float64(len(sorted)-1) * q
	lo, hi := int(math.Floor(pos)), int(math.Ceil(pos))
	return sorted[lo] + (sorted[hi]-sorted[lo])*(pos-float64(lo))
}
