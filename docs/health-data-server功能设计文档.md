# 健康数据分析服务端功能设计文档

Windows 后端程序名为 `health-bag-server.exe`，负责导入 AGV 任务 bag、计算并存储健康指标、提供离线诊断和生成 AI 分析报告。

构建与现场操作见 [README](../README.md)。文件职责和修改入口见 [项目目录与架构](项目目录与架构.md)。

## 1. 功能范围

| 功能        | 当前实现                                     | 输出                    |
| --------- | ---------------------------------------- | --------------------- |
| bag 导入    | 扫描外部 FTP 的本地接收目录，按真实车辆 ID 处理稳定的 ROS1 bag | 任务主记录、指标及事件明细         |
| 原始文件处置    | 事务提交并核验源文件后，按配置删除或移动备份                   | 删除或备份日志，备份模式下保留原始 bag |
| 离线诊断      | 按历史基线评估已入库任务，可启用试验算法回放                   | 指标趋势、基线、异常区段和处置建议     |
| Claude 分析 | 按当前报告和筛选条件整理摘要，由后端调用本机 Claude CLI        | 中文概况、主要发现、排查建议和数据局限   |

车辆采集和 FTP 接收由外部系统负责。网页以已经入库的任务为分析对象，当前范围是离线诊断。在线告警、车辆控制和故障自动归因尚未接入。

## 2. 系统结构

```mermaid
flowchart LR
    Vehicle["AGV 车端"] --> FTP["外部 FTP"]
    FTP --> Incoming["车辆接收目录"]
    Browser["Vue 离线诊断页面"]
    subgraph Backend["Go 后端进程"]
        Ingest["扫描、校验和解析 bag"]
        Metrics["任务级指标计算"]
        API["本地 HTTP 服务"]
        Diagnosis["历史基线与试验算法"]
        AI["AI 摘要与报告处理"]
        Ingest --> Metrics
        API --> Diagnosis
        API --> AI
        AI --> Diagnosis
    end
    Incoming --> Ingest
    Metrics --> Database[("MySQL")]
    Database --> Diagnosis
    Browser <--> API
    AI <--> Claude["本机 Claude CLI"]
    Ingest --> Backup["按配置删除或移动原始 bag"]
```

后端默认监听 `127.0.0.1:8090`，同时提供诊断 API 和配置文件同级的 `frontend/dist`。导入生成的业务数据存入 MySQL，诊断与试验回放在请求时计算。

## 3. bag 导入与指标计算

### 3.1 导入流程

```mermaid
flowchart TD
    Scan["扫描配置的车辆接收目录"] --> Stable{"文件达到稳定时间"}
    Stable -->|否| Scan
    Stable -->|是| Parse["复制临时快照、校验并解析 bag"]
    Parse --> Calculate["计算指标及数据质量摘要"]
    Calculate --> Commit{"MySQL 事务是否确认提交"}
    Commit -->|否| Retry["保留源文件，等待重试"]
    Commit -->|是| Verify["核验源文件身份、大小、修改时间和 SHA-256"]
    Verify --> Disposition{"delete_bag_after_import"}
    Disposition -->|true| Delete["删除源文件"]
    Disposition -->|false| Move["移到同级的车辆备份目录"]
```

车辆 ID 来自 `inputs[].robot_id`。任务起终点和起止时间来自 bag 内的 `/nav_manager/mission_info`。每个 bag 对应一个有效任务，相同内容的重复任务摘要可合并。未识别话题参与容器完整性检查，业务分析只解码支持的消息。

默认每 5 秒扫描一次，文件大小和修改时间稳定 60 秒后处理，使用 1 个 worker。支持无压缩、LZ4 和 BZ2，默认单个 bag 最大 1 GiB、最多 500 万条消息。

解析、数据库写入、源文件核验或文件处置失败时，源文件留在原处，默认 60 秒后重试。事务已提交但源文件尚未处置时，下次可通过任务去重继续处理。备份模式按 `robot_<robot_id>_backup` 命名，例如 `robot_4_backup`。备份目录与接收目录并列，遇到同名文件时放入独立子目录。

### 3.2 输入话题与产出

| ROS 话题                               | 处理口径                                               | 目标表                        |
| ------------------------------------ | -------------------------------------------------- | -------------------------- |
| `/nav_manager/mission_info`          | 提取任务起终点、起止时间。结合车辆 ID 生成唯一任务键                       | `health_task`              |
| `/nav_manager/nav_reach_precision`   | 保存三类 X/Y/Yaw 原值、补偿类型和 JSON。字段语义按车端来源保留             | `health_reach_precision`   |
| `/nav_manager/process_control_error` | 计算横向和航向绝对误差的均值、最大值、P95、超限采样点数及定位跳动计数               | `health_process_control`   |
| `/emma_odom`                         | 对角速度分段、重采样并计算频谱峰值。配置幅值阈值后统计扭动事件和持续时间               | `health_twisting`          |
| `/mux_vel`、`/jz_cmd_feedback`        | 按通道配对指令和反馈，计算速度及误差统计、超限次数和平均阶跃响应时间                 | `health_actuator_tracking` |
| `/ibvs_constrained_action/result`    | 保存 Action 状态、执行耗时、原始位姿和消息 JSON。配置期望位姿且四元数有效时计算对接误差 | `health_servo_result`      |

过程控制误差的默认超限阈值为横向 2 cm、航向 2°。过程误差、角速度和执行器指令与反馈的逐帧数据在导入期间参与计算，MySQL 保存其任务级结果。保留原始 bag 后可以从源数据重新计算。

## 4. 离线诊断与 AI 报告

### 4.1 指标与历史基线

诊断读取任务及五类子表，从已入库的汇总和事件计算任务级指标。页面按分析对象筛选，详情展示所选指标的趋势、历史基线和相关任务。 [诊断查询](../server/diagnosis/report.go#L114)

| 分析对象 | 当前诊断指标与口径 |
| --- | --- |
| 过程控制误差 | 横向和航向绝对误差的均值、P95、最大值和超限样本率。横向误差以 mm 展示，航向误差以度展示。超限样本率按对应方向的超限点数除以过程控制样本数。 |
| 执行器跟踪 | 按通道展示指令反馈误差 MAE、P95、平均阶跃响应延迟和超限率。超限率按超限配对数除以有效配对数，响应延迟使用入库时算出的平均值。 |
| 到点精度 | 按到点类型和控制、闭环、定位三种上报来源分析 X/Y/Yaw 的绝对值 P95 及平面距离 P50/P95。平面距离按 `√(X² + Y²)` 计算，保留车端上报单位。上报值可能含自学习补偿量，实测到点精度需要现场复核。 |
| 车辆扭动 | 展示主频、峰值幅值、每任务分钟扭动次数、累计持续时间和最大单次持续时间。事件频次和时长使用入库时按配置阈值判定的结果。 |
| 定位跳动 | 以任务内跳动次数除以任务时长，折算为每任务分钟跳动次数。 |
| 伺服对接 | 按标签和伺服类型统计任务内执行耗时、X/Y/Z/Yaw 绝对对接误差及平面误差的 P95。对接误差使用入库时根据期望位姿算出的派生值。详情并列展示历史和评估期的中位数、P95 与任务数。 |

同点位多车对比使用评估期数据，要求至少两辆车的地图、载荷、终点、到点类型、指标和分析版本一致，且地图与载荷已知。先计算每辆车的中位数，再展示这些车辆中位数的中位数和四分位距。 [指标计算](../server/diagnosis/metrics.go#L54) · [到点与多车对比](../server/diagnosis/reach.go)

#### 任务综合模型的七项输入

下列七项用于任务综合 Isolation Forest 模型。

| 序号 | 任务级指标        | 含义                                  |
| -- | ------------ | ----------------------------------- |
| 1  | 横向绝对误差 P95   | 横向绝对误差的第 95 百分位。页面单位为 mm            |
| 2  | 横向误差超限样本率    | 超过横向误差阈值的采样点数除以过程控制采样点数。页面单位为 %     |
| 3  | 定位跳动率        | 任务内定位跳动次数除以任务时长。页面单位为次/任务分钟         |
| 4  | 前轮轮速跟踪误差 P95 | 前轮有效配对中，指令与反馈差值绝对值的第 95 百分位。单位为 m/s |
| 5  | 前轮轮速跟踪误差 MAE | 前轮有效配对的平均绝对误差。单位为 m/s               |
| 6  | 后轮轮速跟踪误差 P95 | 后轮有效配对中，指令与反馈差值绝对值的第 95 百分位。单位为 m/s |
| 7  | 后轮轮速跟踪误差 MAE | 后轮有效配对的平均绝对误差。单位为 m/s               |

**七项指标齐全**指同一个任务的七项输入都有有效数值。表中的前三项要求过程控制状态为 `ok`、至少 30 个样本且横向 P95 有值，定位跳动率还要求跳动计数有值。前后轮各自要求 `ok` 或 `partial`、至少 30 个有效配对、配对率不低于 80%，并具有相应的统计值。有效的零值可以计入。单指标回放按各自有效样本运行。 [组合特征检查](../server/diagnosis/isolation.go#L23)

#### 数据状态

| 记录类型  | `ok`                          | `partial`                     |
| ----- | ----------------------------- | ----------------------------- |
| 过程控制  | 有过程控制样本，已计算统计量。是否达到诊断样本门槛另行检查 | 当前过程控制实现使用 `ok` 或 `missing`   |
| 执行器跟踪 | 有指令和反馈，参与配对的反馈样本全部找到合格指令      | 有成功配对，也有反馈未能配对。误差统计只使用成功配对的数据 |

跟踪配对为每条反馈选取时间最近且不晚于该反馈的指令，默认最大时间差为 0.1 秒。配对率为 `成功配对数 ÷（成功配对数 + 未配对反馈数）`。例如 100 条参与配对的反馈中有 95 条成功，状态为 `partial`，配对率为 95%，达到轮速诊断的配对门槛。`ok` 和 `partial` 表示数据处理或配对情况，异常结论由历史基线和试验算法给出。 [过程控制计算](../service/analysis/analysis.go#L144) · [执行器配对逻辑](../service/analysis/tracking.go#L37)

历史窗口从**评估起始时刻向前**取 3、7 或 14 天。任务须在历史窗口内开始，且结束时间不晚于评估起点，才可进入基线。基线按车辆、有向路径、地图、载荷、分析版本和指标分组。超限率、执行器跟踪、扭动及伺服误差还按相关分析参数分组。到点按类型比较，伺服按标签和伺服类型比较。

每组至少有 10 个有效历史任务，且任务开始时刻分布在至少 2 个 UTC 采样日，才具备计算判定上限的样本条件。上限公式为 `max(历史 P95, 历史中位数 + max(3 × 1.4826 × MAD, 指标最小偏移量))`，其中 MAD 表示中位绝对偏差。到点上报值使用历史分布估计偏移量，历史 MAD 为 0 且 P95 等于中位数时仅展示趋势。

评估任务超过上限后标记异常。相邻超限任务间隔不超过 24 小时时可合并为异常区段，连续 3 次异常建议现场检查。过程控制、执行器跟踪、车辆扭动、定位跳动和伺服对接支持跨车升级规则。多车在同地图、同载荷和同有向路径的重叠时段连续偏离各自基线时，可升级为研发介入。到点超限标为上报值高于基线，有匹配车辆时提供同点位比较数据。基线不足时，详情仍可展示有值的评估点。 [基线与异常规则](../server/diagnosis/report.go#L228)

### 4.2 试验算法回放

| 算法                     | 原理                                               | 在本项目中的作用和条件                                                                                                                                                                                                |
| ---------------------- | ------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| EWMA（指数加权移动平均）         | 每次用当前值与上一期平滑值加权更新，较早任务的影响逐步衰减                    | 发现单项指标近期整体抬高，例如轮速误差逐渐增大。当前权重为 0.2，连续有效评估任务至少 5 个，平滑分数超过控制上限时提示上移。 [NIST EWMA](https://www.itl.nist.gov/div898/handbook/pmc/section3/pmc314.htm)                                                            |
| CUSUM（累积和）             | 逐次累计相对历史水平的正向偏差，每步扣除参考偏移，累积值最低为 0                | 识别单项指标多次小幅偏高形成的累积信号。连续有效评估任务至少 5 个，参考偏移为 0.5，累积值超过 5 时提示上移。 [NIST CUSUM](https://www.itl.nist.gov/div898/handbook/pmc/section3/pmc323.htm)                                                                 |
| PELT（带剪枝的精确变化点检测）      | 把有序任务划分成若干段，用段内平方误差衡量拟合效果，并为每个变化点增加惩罚，通过剪枝减少候选分段 | 回溯单项指标的均值从哪一段开始升高。至少 16 个连续有效点，每段至少 8 个，标记均值升高后的首个任务。 [PELT 原论文](https://arxiv.org/abs/1101.1438)                                                                                                          |
| Isolation Forest（孤立森林） | 多棵树随机选指标和切分值，将任务逐层分开。平均越早被隔离的任务，异常分数越高 | 任务综合指标和车辆扭动分别评分。每组至少 60 个所需指标齐全的历史任务且覆盖 2 个 UTC 采样日，较早的约三分之二用于训练，其余用于校准阈值。评估任务须具备对应模型的全部有效输入。 [Isolation Forest 原论文](https://cs.nju.edu.cn/_upload/tpl/01/0b/267/template267/zhouzh.files/publication/tkdd11.pdf) |

EWMA、CUSUM 和 PELT 各自分析一条指标序列。程序按历史中位数和 MAD 等基线统计量对指标标准化，缺少历史基线时跳过，遇到无效点或相邻任务间隔超过 24 小时时重开序列。各算法的命中及覆盖情况在诊断页展示，候选结果的处置建议为「继续观察」。 [单指标回放](../server/diagnosis/replay.go#L68)

任务综合模型联合使用第 4.1 节的七项指标。扭动模型使用主频和峰值幅值，配置了事件判定阈值的任务组还使用每任务分钟扭动次数和累计持续时间。两种模型各自要求训练数据至少两项指标有变化。页面分别显示任务指标组合异常和扭动指标组合异常。 [扭动特征](../server/diagnosis/metrics.go#L180) · [模型评分与校准](../server/diagnosis/isolation.go#L60)

### 4.3 Claude 报告

运行诊断后，根据车辆、路径、分析对象、处置建议、算法和「仅异常」筛选结果，再点击「AI 算法分析」。后端重新查询任务，按异常、处置级别和时间排序，最多选取 **100 条结果摘要**。摘要包含车辆和路径编号、任务 ID、分析对象、指标、基线、异常及筛选命中计数，有数据时附带伺服评估期分布和到点多车比较。报告返回当前页面。 [AI 摘要与筛选](../server/diagnosis/ai.go#L137)

后端同一时刻执行一个 AI 请求。CLI 随请求上下文取消，应用层未对 Claude 执行阶段设置固定超时。运行后端的账号需要能在 PATH 中找到 Claude CLI，或配置 `HEALTH_BAG_CLAUDE_PATH` 指向绝对路径，并具备可用的登录状态。

### 4.4 接口

| 路由                        | 输入                                                                        | 输出                                                           |
| ------------------------- | ------------------------------------------------------------------------- | ------------------------------------------------------------ |
| `GET /`、`GET /assets/...` | 浏览器访问页面或静态资源                                                              | Vue 页面及构建产物                                                  |
| `GET /api/diagnosis`      | `from`、`to`、`history`、`replay`                                            | `version`、`from`、`to`、`historyFrom`、`series`，启用回放时含 `replay` |
| `POST /api/diagnosis/ai`  | 相同查询参数和 JSON 筛选对象，字段为 `robot`、`path`、`category`、`action`、`algorithm`、`onlyAnomalies` | `report`、`included`、`total` |

`from` 和 `to` 接受 RFC3339，评估按任务开始时间取 `[from, to)`，范围最长 31 天。页面日期按浏览器时区转换，所选结束日包含在评估中。查询上限为 20,000 个任务，包含历史候选。AI 请求体须使用 `application/json`，其中 `onlyAnomalies` 为布尔值，其他筛选字段为字符串。

诊断序列通过 `metric.category` 提供分析对象，通过 `group.subject` 标识到点类型或伺服标签与类型。可用时，伺服序列返回 `evaluation`，到点序列返回 `pointComparison`。 [诊断响应字段](../server/diagnosis/report.go#L22)

## 5. 数据库结构设计

ER 图列出主键、索引涉及的列及逻辑关联列。复合索引的名称和列顺序见下方索引表。

图中的连线表示 `子表.task_id → health_task.id` 的**逻辑关联**。按正常写入路径，每个任务固定写入一条过程控制和一条扭动汇总，其他子表依实际事件或通道写入零到多条。

```mermaid
erDiagram
    health_task ||--|| health_process_control : "过程控制"
    health_task ||--|| health_twisting : "扭动汇总"
    health_task ||..o{ health_reach_precision : "到点事件"
    health_task ||..o{ health_actuator_tracking : "执行器通道"
    health_task ||..o{ health_servo_result : "伺服事件"

    health_task {
        bigint_unsigned id PK "自增"
        char(64) task_key UK
        bigint robot_id "车辆时间索引第 1 列"
        varchar(128) map_name "地图终点索引第 1 列"
        bigint finish_id "地图终点索引第 2 列"
        decimal start_timestamp "车辆时间索引第 2 列，地图终点索引第 3 列"
    }

    health_process_control {
        bigint_unsigned task_id PK "关联 health_task.id"
    }

    health_twisting {
        bigint_unsigned task_id PK "关联 health_task.id"
    }

    health_reach_precision {
        bigint_unsigned id PK "自增"
        bigint_unsigned task_id "普通索引，关联 health_task.id"
        char(64) event_key UK
    }

    health_actuator_tracking {
        bigint_unsigned id PK "自增"
        bigint_unsigned task_id "复合唯一索引第 1 列，关联 health_task.id"
        varchar(64) channel "复合唯一索引第 2 列"
    }

    health_servo_result {
        bigint_unsigned id PK "自增"
        bigint_unsigned task_id "普通索引，关联 health_task.id"
        char(64) event_key UK
    }
```


### 5.1 唯一性与查询索引

| 表                          | 索引                                     | 类型及列顺序                                      |
| -------------------------- | -------------------------------------- | ------------------------------------------- |
| `health_task`              | `idx_health_task_task_key`             | 唯一 `(task_key)`                             |
| `health_task`              | `idx_health_robot_time`                | 普通 `(robot_id, start_timestamp)`            |
| `health_task`              | `idx_health_map_finish`                | 普通 `(map_name, finish_id, start_timestamp)` |
| `health_reach_precision`   | `idx_health_reach_precision_task_id`   | 普通 `(task_id)`                              |
| `health_reach_precision`   | `idx_health_reach_precision_event_key` | 唯一 `(event_key)`                            |
| `health_actuator_tracking` | `idx_health_tracking_channel`          | 复合唯一 `(task_id, channel)`                   |
| `health_servo_result`      | `idx_health_servo_result_task_id`      | 普通 `(task_id)`                              |
| `health_servo_result`      | `idx_health_servo_result_event_key`    | 唯一 `(event_key)`                            |

过程控制和扭动表用 `task_id` 作为非自增主键。其余四张表的 `id` 为自增主键。伺服耗时和派生误差在数据库中的列名为 `duration` 和 `error_*`，模型 JSON 标签为 `servo_duration` 和 `servo_error_*`。

### 5.2 事务与数据保留

- `task_key` 来自车辆 ID、起点、终点、开始时间和结束时间。`data_digest` 是解析后的业务结果摘要，用于判断同一任务的业务内容是否一致。
- 新任务及其所有子表记录在同一个事务中写入。任务键与业务摘要都相同则复用已有结果。同一任务键对应不同摘要时，事务返回冲突，源 bag 留待核对。
- 任务起止时间以秒保存，到点及伺服事件时间以纳秒保存。地图、载荷、部分派生指标可用 `NULL` 表示未知或无法计算。结合 `status` 和 `quality` 可区分缺样、未标定等情况。
- 数据库保存导入后的业务结果。原始 bag 文件、逐帧遥测和 AI 报告由各自链路处理，业务表中没有相应的文件仓库或报告历史表。

## 6. 部署与验收要点

部署时将配置文件、对应 exe 和完整的 `frontend/dist` 放到现场目录。可在部署目录运行 `.\health-bag-server.exe`

| 场景       | 核对结果                                       |
| -------- | ------------------------------------------ |
| 新 bag 入库 | MySQL 产生一条任务主记录及对应子表数据，日志记录任务标识和文件 SHA-256 |
| 同任务重复交付  | 业务摘要一致时保持已有记录，业务摘要冲突时保留源文件并报错              |
| 备份模式     | 启动日志显示 `入库后删除原始bag=false`，成功后日志给出实际备份路径    |
| 历史基线不足   | 样本统计只包含所选历史窗口内同组的有效任务，评估期数据仍可查看            |
| AI 报告    | 页面显示实际纳入结果数及命中总数。取消当前分析后，后端会结束相应 CLI 调用    |
