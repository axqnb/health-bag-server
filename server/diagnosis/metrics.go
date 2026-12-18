package diagnosis

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"

	"health-bag-server/config"
	"health-bag-server/model"
)

const (
	categoryControl  = "过程控制误差"
	categoryTracking = "执行器跟踪"
	categoryJump     = "定位跳动"
	categoryTwisting = "车辆扭动"
	categoryServo    = "伺服对接"
	categoryReach    = "到点精度"
	driveForest      = "Isolation Forest 异常分数"
	twistingForest   = "扭动指标组合异常分数"
)

type metricSample struct {
	group group
	point point
}

func (s metricSample) observe(category, name, unit string, floor float64, settings string, value *float64) observation {
	s.group.MetricName, s.group.MetricConfig = name, settings
	s.point.Value = scaled(value, 1)
	return observation{
		group: s.group, point: s.point,
		metric: metric{Name: name, Unit: unit, Category: category, Floor: floor},
	}
}

func (o observation) forForest(name string) observation {
	o.forest = name
	return o
}

func scaled(value *float64, factor float64) *float64 {
	if value != nil {
		if v := *value * factor; model.Finite(v) {
			return model.Float(v)
		}
	}
	return nil
}

func settingsKey(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func observations(task model.Task, process model.ProcessControl, channels []model.ActuatorTracking, twisting model.Twisting, servo []model.ServoResult, reach []model.ReachPrecision) []observation {
	start, startErr := model.SecondsToNS(json.Number(task.StartTimestamp))
	end, endErr := model.SecondsToNS(json.Number(task.EndTimestamp))
	if startErr != nil || endErr != nil || start >= end {
		return nil
	}
	s := metricSample{
		point: point{ID: task.ID, Key: task.TaskKey, Start: float64(start) / 1e9, End: float64(end) / 1e9},
		group: group{RobotID: task.RobotID, StartID: task.StartID, FinishID: task.FinishID, Version: task.AnalysisVersion},
	}
	if s.point.End <= s.point.Start {
		return nil
	}
	if task.MapName != nil {
		s.group.Map = *task.MapName
	}
	if task.IsLoading != nil {
		s.group.Load = "空载"
		if *task.IsLoading {
			s.group.Load = "带载"
		}
	}
	var quality struct {
		Analysis config.Analysis `json:"analysis_config"`
	}
	// 依据任务入库时使用的参数比较历史，同名指标的计算口径可能不同。
	_ = json.Unmarshal([]byte(task.Quality), &quality)
	items := controlObservations(s, process, quality.Analysis)
	items = append(items, trackingObservations(s, channels, quality.Analysis.Tracking)...)
	items = append(items, twistingObservations(s, twisting, quality.Analysis.Twisting)...)
	items = append(items, servoObservations(s, servo, quality.Analysis.ServoExpected)...)
	return append(items, reachObservations(s, reach)...)
}

func controlObservations(s metricSample, row model.ProcessControl, cfg config.Analysis) []observation {
	s.point.Status, s.point.Samples = row.Status, row.SampleCount
	var lateral, heading model.Stats
	var lateralRate, headingRate, jumpRate *float64
	if row.Status == "ok" && row.SampleCount >= 30 {
		if row.LinearError.P95 != nil {
			lateral = row.LinearError
			lateralRate = model.Float(100 * float64(row.LateralExceedCount) / float64(row.SampleCount))
			if row.JumpCount != nil {
				jumpRate = model.Float(float64(*row.JumpCount) * 60 / (s.point.End - s.point.Start))
			}
		}
		if row.AngularError.P95 != nil {
			heading = row.AngularError
			headingRate = model.Float(100 * float64(row.HeadingExceedCount) / float64(row.SampleCount))
		}
	}
	const degrees = 180 / math.Pi
	return []observation{
		s.observe(categoryControl, "横向绝对误差 P95", "mm", 1, "", scaled(lateral.P95, 1000)).forForest(driveForest),
		s.observe(categoryJump, "定位跳动率", "次/任务分钟", 1, "", jumpRate).forForest(driveForest),
		s.observe(categoryControl, "横向误差超限样本率", "%", 1, fmt.Sprint(cfg.LateralThreshold), lateralRate).forForest(driveForest),
		s.observe(categoryControl, "横向绝对误差均值", "mm", 1, "", scaled(lateral.Mean, 1000)),
		s.observe(categoryControl, "横向绝对误差最大值", "mm", 1, "", scaled(lateral.Max, 1000)),
		s.observe(categoryControl, "航向绝对误差均值", "°", 0.1, "", scaled(heading.Mean, degrees)),
		s.observe(categoryControl, "航向绝对误差 P95", "°", 0.1, "", scaled(heading.P95, degrees)),
		s.observe(categoryControl, "航向绝对误差最大值", "°", 0.1, "", scaled(heading.Max, degrees)),
		s.observe(categoryControl, "航向误差超限样本率", "%", 1, fmt.Sprint(cfg.HeadingThreshold), headingRate),
	}
}

func trackingObservations(s metricSample, rows []model.ActuatorTracking, cfg config.Tracking) []observation {
	const front, rear = "front_wheel_speed", "rear_wheel_speed"
	channels := make(map[string]model.ActuatorTracking, len(rows)+2)
	channels[front], channels[rear] = model.ActuatorTracking{}, model.ActuatorTracking{}
	for _, channel := range cfg.Channels {
		channels[channel.Name] = model.ActuatorTracking{Quantity: channel.Quantity}
	}
	for _, row := range rows {
		channels[row.Channel] = row
	}
	names := []string{front, rear}
	for name := range channels {
		if name != front && name != rear {
			names = append(names, name)
		}
	}
	sort.Strings(names[2:])
	settings := settingsKey(cfg)
	items := make([]observation, 0, 4*len(names))
	for _, channel := range names {
		row := channels[channel]
		s.point.Status, s.point.Samples = row.Status, row.SampleCount
		s.point.Coverage = nil
		var p95, mae, delay, rate *float64
		if total := row.SampleCount + row.UnmatchedCount; total > 0 {
			coverage := float64(row.SampleCount) / float64(total)
			s.point.Coverage = model.Float(coverage)
			if (row.Status == "ok" || row.Status == "partial") && row.SampleCount >= minPairs && coverage >= minCoverage {
				p95, delay = row.SpeedError.P95, row.ResponseDelay
				if p95 != nil {
					mae = row.SpeedError.Mean
				}
				rate = model.Float(100 * float64(row.SpeedExceedCount) / float64(row.SampleCount))
			}
		}
		label, unit, forest := "通道 "+channel+" ", "车端配置单位", ""
		switch row.Quantity {
		case "linear":
			unit = "m/s"
		case "angular":
			unit = "rad/s"
		}
		switch channel {
		case front:
			label, unit, forest = "前轮轮速", "m/s", driveForest
		case rear:
			label, unit, forest = "后轮轮速", "m/s", driveForest
		}
		items = append(items,
			s.observe(categoryTracking, label+"跟踪误差 P95", unit, 0.01, settings, p95).forForest(forest),
			s.observe(categoryTracking, label+"跟踪误差 MAE", unit, 0.01, settings, mae).forForest(forest),
			s.observe(categoryTracking, label+"平均响应延迟", "s", 0.01, settings, delay),
			s.observe(categoryTracking, label+"跟踪误差超限率", "%", 1, settings, rate),
		)
	}
	return items
}

func twistingObservations(s metricSample, row model.Twisting, cfg config.Twisting) []observation {
	s.point.Status, s.point.Samples = row.Status, row.SampleCount
	settings := settingsKey(cfg)
	var rate *float64
	if row.EpisodeCount != nil {
		rate = model.Float(float64(*row.EpisodeCount) * 60 / (s.point.End - s.point.Start))
	}
	forestEvents := ""
	if cfg.AmplitudeThreshold != nil || row.EpisodeCount != nil {
		forestEvents = twistingForest
	}
	return []observation{
		s.observe(categoryTwisting, "扭动主频", "Hz", 0.05, settings, row.DominantFreq).forForest(twistingForest),
		s.observe(categoryTwisting, "扭动峰值幅值", "rad/s", 0.01, settings, row.MainFreqDominant).forForest(twistingForest),
		s.observe(categoryTwisting, "单位时间扭动次数", "次/任务分钟", 1, settings, rate).forForest(forestEvents),
		s.observe(categoryTwisting, "扭动累计持续时间", "s", 0.1, settings, row.TwistingDurationTotal).forForest(forestEvents),
		s.observe(categoryTwisting, "扭动最大单次持续时间", "s", 0.1, settings, row.TwistingDurationMax),
	}
}

func servoObservations(s metricSample, events []model.ServoResult, expected *config.ExpectedPose) []observation {
	type target struct{ tagID, servoType int32 }
	groups := make(map[target][]model.ServoResult)
	for _, event := range events {
		key := target{event.TagID, event.VSType}
		groups[key] = append(groups[key], event)
	}
	settings := settingsKey(expected)
	var items []observation
	for key, rows := range groups {
		s.group.Subject = fmt.Sprintf("标签 %d · 伺服类型 %d", key.tagID, key.servoType)
		s.point.Status = "ok"
		var duration, x, y, z, yaw, planar []float64
		for _, row := range rows {
			if row.Duration >= 0 && model.Finite(row.Duration) {
				duration = append(duration, row.Duration)
			}
			x = appendAbsolute(x, row.ErrorX, 1000)
			y = appendAbsolute(y, row.ErrorY, 1000)
			z = appendAbsolute(z, row.ErrorZ, 1000)
			yaw = appendAbsolute(yaw, row.ErrorYaw, 180/math.Pi)
			if row.ErrorX != nil && row.ErrorY != nil {
				value := math.Hypot(*row.ErrorX, *row.ErrorY)
				planar = appendAbsolute(planar, &value, 1000)
			}
		}
		for _, stat := range []struct {
			name, unit, config string
			floor              float64
			values             []float64
		}{
			{"伺服执行耗时 P95", "车端上报单位", "", 0.01, duration},
			{"伺服平面对接误差 P95", "mm", settings, 1, planar},
			{"伺服 X 绝对对接误差 P95", "mm", settings, 1, x},
			{"伺服 Y 绝对对接误差 P95", "mm", settings, 1, y},
			{"伺服 Z 绝对对接误差 P95", "mm", settings, 1, z},
			{"伺服 Yaw 绝对对接误差 P95", "°", settings, 0.1, yaw},
		} {
			s.point.Samples = int64(len(stat.values))
			var value *float64
			if len(stat.values) > 0 {
				sort.Float64s(stat.values)
				value = model.Float(quantile(stat.values, 0.95))
			}
			items = append(items, s.observe(categoryServo, stat.name, stat.unit, stat.floor, stat.config, value))
		}
	}
	return items
}

func appendAbsolute(values []float64, value *float64, factor float64) []float64 {
	if valid := scaled(value, factor); valid != nil {
		return append(values, math.Abs(*valid))
	}
	return values
}

func inspectionReason(category string) string {
	switch category {
	case categoryTracking:
		return "核对执行器指令和反馈时间、采样质量及轮组状态。"
	case categoryServo:
		return "核对同标签的对接环境、期望位姿和伺服结果记录。"
	case categoryTwisting:
		return "对照里程计和任务工况，复查扭动主频、幅值和持续时间。"
	case categoryReach:
		return "核对同点位的到点类型、上报字段和自学习记录，确认实测到点误差。"
	default:
		return "复查同车其他路径及同路径其他车辆，检查地面、地图和定位日志。"
	}
}
