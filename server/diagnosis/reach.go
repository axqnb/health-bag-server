package diagnosis

import (
	"fmt"
	"math"
	"sort"

	"health-bag-server/model"
)

func reachObservations(s metricSample, events []model.ReachPrecision) []observation {
	grouped := make(map[int][]model.ReachPrecision)
	for _, event := range events {
		grouped[event.CompensationType] = append(grouped[event.CompensationType], event)
	}
	var items []observation
	for kind, rows := range grouped {
		s.group.Subject = fmt.Sprintf("到点类型 %d", kind)
		s.point.Status = "上报原值"
		for _, source := range []struct {
			label string
			pose  func(model.ReachPrecision) model.PoseError
		}{
			{"控制", func(row model.ReachPrecision) model.PoseError { return row.Control }},
			{"闭环", func(row model.ReachPrecision) model.PoseError { return row.ClosedLoop }},
			{"定位", func(row model.ReachPrecision) model.PoseError { return row.Locate }},
		} {
			var x, y, yaw, distance []float64
			for _, row := range rows {
				p := source.pose(row)
				if model.Finite(p.X, p.Y, p.Yaw) {
					x, y, yaw = append(x, math.Abs(p.X)), append(y, math.Abs(p.Y)), append(yaw, math.Abs(p.Yaw))
					if v := math.Hypot(p.X, p.Y); model.Finite(v) {
						distance = append(distance, v)
					}
				}
			}
			for _, stat := range []struct {
				name   string
				values []float64
				q      float64
			}{
				{" X 绝对值 P95", x, 0.95},
				{" Y 绝对值 P95", y, 0.95},
				{" Yaw 绝对值 P95", yaw, 0.95},
				{" 平面距离 P50", distance, 0.5},
				{" 平面距离 P95", distance, 0.95},
			} {
				s.point.Samples = int64(len(stat.values))
				var value *float64
				if len(stat.values) > 0 {
					sort.Float64s(stat.values)
					value = model.Float(quantile(stat.values, stat.q))
				}
				// 到点话题可能携带自学习补偿量，保留来源和车端单位。
				items = append(items, s.observe(categoryReach, "到点"+source.label+"上报"+stat.name, "车端上报单位", 0, "", value))
			}
		}
	}
	return items
}

func compareReachVehicles(rows []series, from, to float64) {
	type cohort struct {
		Map, Load, Subject, Metric, Version string
		FinishID                            uint32
	}
	groups := make(map[cohort][]int)
	for i, s := range rows {
		g := s.Group
		if s.Metric.Category == categoryReach && g.Map != "" && g.Load != "" {
			key := cohort{g.Map, g.Load, g.Subject, g.MetricName, g.Version, g.FinishID}
			groups[key] = append(groups[key], i)
		}
	}
	for _, indices := range groups {
		perRobot := make(map[int64][]float64)
		for _, index := range indices {
			s := rows[index]
			for _, p := range s.Points {
				if eligibleValue(p, from, to) {
					perRobot[s.Group.RobotID] = append(perRobot[s.Group.RobotID], *p.Value)
				}
			}
		}
		if len(perRobot) < 2 {
			continue
		}
		// 先算单车中位数，避免任务次数多的车辆主导点位对比。
		medians := make([]float64, 0, len(perRobot))
		for _, values := range perRobot {
			sort.Float64s(values)
			medians = append(medians, quantile(values, 0.5))
		}
		sort.Float64s(medians)
		summary := pointComparison{
			Vehicles: len(medians),
			Median:   quantile(medians, 0.5),
			IQR:      quantile(medians, 0.75) - quantile(medians, 0.25),
		}
		for _, index := range indices {
			rows[index].PointComparison = &summary
		}
	}
}
