# AGV 运维平台

Go + MySQL 后端从外部 FTP 的本地接收目录导入 ROS1 bag，按任务计算健康指标。一个后端进程同时提供 Vue 离线诊断页面、诊断 API 和 bag 导入。页面支持历史基线、试验算法回放及 Claude 诊断报告。目前的诊断基于已入库任务，实时监控和在线告警尚未接入。

功能流程、接口和数据库关系图见 [health-data-server 功能设计文档](docs/health-data-server功能设计文档.md)。开发维护见 [项目目录与架构说明](docs/项目目录与架构.md)。需求背景见 [AGV 云端运维平台需求分解](docs/AGV云端运维平台需求分解.md)。

## 构建与部署

### Windows 构建

构建需要 Go 1.23 或更高版本、Node.js 和 npm。Go 依赖包括公司私有 MCS 模块 `v0.0.45`，构建机需要能够访问该模块或已有模块缓存。

```powershell
Set-Location D:\GoLanguage\health-bag-server
Push-Location frontend
npm.cmd ci
npm.cmd run build
Pop-Location
go build -o .\health-bag-server.exe .
```

前端产物是完整的 `frontend/dist`。后端构建直接替换项目根目录的 `health-bag-server.exe`，更新现场时从项目根目录复制该文件。

### 现场部署

以下以 Windows 现场目录 `D:\axq` 为例。将新版 exe、现场配置和完整的前端产物放成以下结构。

```text
D:\axq\
├── health-bag-server.exe
├── health_server.yml
└── frontend/
    └── dist/
        ├── index.html
        └── assets/
```

确认 MySQL 已启动，所有 `inputs.directory` 都存在。进入部署目录后启动程序。

```powershell
Set-Location D:\axq
.\health-bag-server.exe -config .\health_server.yml
```

本地开发时可在项目根目录运行 `.\health-bag-server.exe`。省略 `-config` 时，程序读取**当前工作目录**的 `health_server.yml`。前端产物始终从配置文件所在目录下的 `frontend/dist` 读取。

浏览器在部署机本地打开 [AGV 运维平台](http://127.0.0.1:8090/)。默认监听 `127.0.0.1:8090`，使用启动日志中的地址访问。部署机运行网页和导入所需的是对应平台的 Go 二进制、前端产物、配置以及可访问的 MySQL 和接收目录。Claude 报告另需在部署机安装并登录 Claude Code。

Linux 部署使用对应平台的二进制和现场路径，退出时支持 SIGTERM。网页和 bag 导入可直接运行发布产物，无需 Go、Node.js、ROS Master 或独立 Web 服务。

### 前端开发

先构建一次前端并启动后端，再在另一个终端进入 `frontend` 运行 `npm.cmd run dev`。在终端显示的地址打开开发页面，默认是 [Vite 开发页](http://127.0.0.1:5173/)。开发和预览通过 Vite 将 `/api` 转发到 `http://127.0.0.1:8090`，可用 `DIAGNOSIS_API_URL` 指定代理目标。

## 运行配置

以下示例开启原始 bag 备份。数据库地址、账号、接收路径和车辆 ID 按现场填写。配置在启动时读取，改动后需要重启。

```yaml
delete_bag_after_import: false

mysql:
  address: '127.0.0.1:3306'
  user: 'your_user'
  password: 'your_password'
  dbname: 'agv_health'

inputs:
  - directory: 'D:\Tools\phpstudy_pro\WWW\ftp_data\robot_4'
    robot_id: 4
  - directory: 'D:\Tools\phpstudy_pro\WWW\ftp_data\robot_95'
    robot_id: 95
```

- `mysql` 配置数据库连接。MCS 初始化会执行 `CREATE DATABASE IF NOT EXISTS`，默认还会迁移业务表。现有表由外部管理时，可设置 `auto_migrate: false` 跳过业务表迁移。
- `inputs` 一项对应一个 FTP 本地接收目录和真实车辆 ID。目录须已存在且互不重叠。接收项可选填固定的 `map_name` 和 `is_loading`，缺失时保存为未知。
- `delete_bag_after_import` 是顶层配置。省略时默认为 `true`，入库成功并核验源文件后删除原始 bag。设为 `false` 时移动到接收目录同级的 `robot_<robot_id>_backup`，如 `robot_4_backup`。首次成功备份时创建目录，同名文件放入独立子目录。备份目录和接收目录不能重叠。
- 默认每 5 秒扫描一次，文件大小与修改时间持续稳定 60 秒后处理，失败间隔 60 秒重试，使用 1 个 worker。默认值见 [config/config.go](config/config.go)。

相对的 `inputs.directory` 和 `work_dir` 均相对于配置文件。默认 `data/work` 暂存本次待解析的 `processing-*.bag`，按需创建，正常处理结束时清理。部署时无需复制 `data`。运行账号需要读取源文件、写入临时目录以及删除或移出接收文件的权限。备份模式还需要写入接收目录的同级位置。

日志由 MCS 输出，可在 exe 所在目录用 `logging.json` 配置。业务日志包含源路径、车辆 ID、任务标识、文件 SHA-256 和源文件处置结果，系统或数据库错误会保留原始报错。用 `Ctrl+C` 正常停止服务。

## bag 导入与去重

1. 扫描配置的接收目录，等待普通 `.bag` 文件稳定后复制临时快照。
2. 校验 ROS1 bag 容器，再解码支持话题和计算任务指标。每个 bag 对应一个有效任务摘要。
3. 使用一个 MySQL 事务保存任务和该任务的指标、事件。任务键由车辆 ID、有向起终点和任务起止时间组成。同键同业务摘要会去重，同键不同摘要会报冲突。
4. 收到提交成功结果后，按文件身份、大小、修改时间和 SHA-256 核验源 bag，再按配置删除或移动备份。

解析失败、映射缺失、业务冲突或事务提交失败时，源 bag 留在接收目录等待重试。提交后处置文件失败时，下次通过业务摘要去重后继续处置。文件稳定检测负责延后尝试，bag 校验负责检查文件完整性。

## 离线诊断与回放

选择评估日期和历史窗口，点击「运行诊断」。历史窗口可选 3、7、14 天，评估期最长 31 天。页面可筛选车辆、路径、处置建议和异常结果。勾选试验算法回放后还可筛选检测方法。点开指标详情可以查对应任务、样本数、配对率、历史基线与趋势。

当前使用七项指标：横向绝对误差 P95、横向误差超限样本率、定位跳动率，以及前轮和后轮各自的跟踪误差 P95、MAE。历史按车辆、有向路径、地图名称、载荷和分析版本分组，部分指标还会区分入库时的分析参数。基线只使用评估前结束的任务。

生成基线阈值至少需要 10 个有效历史任务，覆盖 2 个 UTC 采样日。上限取历史 P95 与中位数加稳健偏移量的较高值。过程控制相关指标至少需要 30 条样本，轮速至少需要 30 个有效配对且配对率达到 80%。连续 3 次异常建议现场检查。多车在同地图、同载荷和同有向路径的重叠时段连续偏离各自基线时，建议研发介入。

勾选「试验算法回放」后，页面同时展示四种算法的候选结果和覆盖情况。直接调用诊断 API 时可用 `replay=1` 启用。回放读取现有任务级指标，不依赖原始 bag。各算法独立出结果，同一任务可能触发多种算法。

| 算法 | 当前回放条件和口径 |
| --- | --- |
| EWMA / CUSUM | 每项指标使用评估期前的历史中位数和 MAD 标准化，沿用基线的 10 个任务、2 个采样日要求。当前序列至少有 5 个连续有效任务。单侧检测指标上移，EWMA 权重为 0.2，CUSUM 参考偏移为 0.5，告警限为 5。 |
| PELT | 采用相同基线标准化，只在评估时段内回溯变化点。每段至少 8 个有效任务，代价为段内残差平方和，惩罚为 `3 × ln(序列长度)`，页面标记均值上移段的首个任务。 |
| Isolation Forest | 同一车辆、路径和工况至少有 60 个七项指标齐全的历史任务，且覆盖至少 2 个采样日。按时间取较早的约三分之二训练，训练集至少有两项指标出现过变化。其余历史任务校准分数上限，取校准 P95 与 0.5 中较高的值。评估任务需要七项指标齐全。 |

单指标回放遇到无效任务或相邻任务间隔超过 24 小时会重新开始。试验算法结果标为「继续观察」，阈值、惩罚和最低样本量待按现场数据复核。已有的基线判定及处置建议仍按上述规则运行。

### Claude AI 诊断报告

运行离线诊断后，在结果区点「AI 算法分析」。报告包含概况、主要发现、排查建议和数据局限。后端根据已运行的日期范围与结果筛选重读诊断数据，优先发送异常和处置级别高的结果，最多发送 100 条。页面显示实际纳入数和命中总数。提交给本机 Claude CLI 的业务数据包括车辆和路径编号、任务 ID、指标、基线及异常摘要。原始 bag 和数据库配置不进入请求。诊断报告仅展示在当前页面。

Claude Code 须安装在后端运行的机器上，并由运行后端的系统用户完成 `claude auth login`。服务默认从 PATH 查找 Claude，也支持 Windows 的 npm 安装入口。如果服务账号的 PATH 中找不到 CLI，可设置 `HEALTH_BAG_CLAUDE_PATH` 为 Claude 可执行文件的绝对路径，Windows 使用实际的 `claude.exe`。生成报告使用该账号的 Claude 额度。后端一次执行一个 AI 请求，等待 CLI 返回，页面可以取消。

## 数据库

只创建以下六张 `health_` 业务表，不修改调度项目的 `mission` 等表：

- `health_task`：车辆、地图、载荷、任务起终点、起止时间、质量说明及计算版本。公共字段通过子表 `task_id` 关联。
- `health_reach_precision`：每条到点事件的三类 x/y/yaw 原值、到点类型和原 JSON。
- `health_process_control`：任务级横向、角度超限样本数，绝对误差均值/最大值/P95，以及定位跳动计数。
- `health_twisting`：角速度统计、频谱峰值和可选扭动事件统计。
- `health_actuator_tracking`：每任务、每配置通道的指令/反馈/误差统计及响应时间。
- `health_servo_result`：Action 结果状态、goal_id、tag_id、vs_type、耗时、原始位姿/JSON，以及可选的对接误差。

模型和实际列定义见 `model/tables.go`。`start_timestamp`、`end_timestamp` 使用 `DECIMAL(20,9)`，bag 消息时间使用纳秒整数。程序不能提高源头 `float64` 时间戳本身的精度。

MySQL 保存任务级汇总以及到点和伺服事件明细。过程控制误差、里程计角速度、执行器指令和反馈的逐帧数据仅用于导入时计算。后续需要复算新的指标时，应从保留的原始 bag 读取数据。

任务唯一键由车辆 ID、起终点、起止时间构成。相同任务、相同业务数据重试不会重复插入指标；同任务不同数据报冲突并保留 bag，不静默覆盖。指标配置、车辆上下文或计算版本变化也可能产生冲突，应明确处理已有业务数据后再重新计算。

## 解析与统计口径

支持以下实际话题：

```text
/nav_manager/mission_info
/nav_manager/nav_reach_precision
/nav_manager/process_control_error
/emma_odom
/mux_vel
/jz_cmd_feedback
/ibvs_constrained_action/result
```

前三个话题先按 bag 自带 ROS 定义解码 `jzstd_msgs/DataCollection`，再解码 `data` JSON。其余按 bag 自带的嵌套定义解析。支持无压缩、LZ4 和 BZ2。默认每个 bag 最大 1 GiB、最多 500 万条消息。单条容器记录及解压后的 chunk 上限为 64 MiB，单个消息数组最多 100 万个元素。超过限制会保留源文件并报错。

只解码和统计支持的话题。未知话题会跳过，仍计入 bag 容器的消息完整性校验。未知话题的内容和数量不影响业务摘要。

一个 bag 必须包含一个有效任务摘要。相同摘要的重复消息可以去重。多个不同任务摘要、摘要缺失、已支持话题的必填字段缺失或消息版本不支持都会拒绝入库。不使用文件名猜测任务信息。任务结束摘要的入包时间允许晚于 `end_timestamp`，过程样本的 bag 记录时间必须位于任务范围内。

### 过程控制

- 横向阈值默认 0.02 m；角度阈值默认 2°，计算时换成弧度。
- `*_exceed_count` 表示超限采样点数，不是独立故障事件次数。
- 误差、速度统计采用绝对值；P95 使用排序后线性插值。
- `loc_jump_times` 按累计计数增量处理；计数回退视作复位分段，避免把每条累计值相加。
- 没有有效样本时，状态为 `missing`，数值指标为 NULL；计数字段必须结合状态解释。

### 到点与伺服

`Closedloop_error` 大小写按现有发布格式识别。当前车端到点字段来自自学习配置/补偿量，服务端保存来源原值并在质量说明中标注，不把它自动解释成本次实测残差。未收到到点消息可能是未开启对应功能、采集开关未开启或该任务没有发布；不能当作误差为零。

伺服原始 `baseToTarget` 及耗时始终保存。只有按需追加了 `analysis.servo_expected_pose`，且四元数有效时，才计算 `T_expected^-1 * T_measured` 的平面 x/y/z/yaw 误差。默认不配置，派生误差为 NULL，表示未知，不将相对目标位姿直接当成误差。当前 bag 没有采到的导航后伺服结果，服务器无法补回。

### 扭动

使用 `/emma_odom.twist.twist.angular.z`，按实际消息时间戳去重、分段和重采样；跨越明显时间缺口不插值。每窗去均值和线性趋势，使用 Hann 窗及 FFT，并校正窗口增益。`dominant_freq` 为 Hz，`main_freq_dominant` 为 rad/s 幅值，不是 PSD 功率。

任务结果取有效窗口中幅值最大的频谱峰值。默认仅计算频谱特征，`has_twisting`、事件数和时长为 NULL。需要判定扭动时，按需追加 `analysis.twisting.amplitude_threshold_rad_s`，填写经过现场标定的幅值阈值；程序会合并连续超限窗口并按最短时长统计事件。事件边界是窗口级估计，正常转弯仍需结合实际场景标定。短于窗口或采样不足时标记 `insufficient`。

### 执行器映射

未配置 `analysis.tracking.channels` 时，程序会识别双舵轮消息。首个执行器类型为 `2`，且电机类型依次为速度环、位置环、速度环、位置环时，按前后轮分别比较电机索引 `0` 和 `2` 的 `data[0]`，单位为 m/s。内置通道的误差阈值为 0.05 m/s，指令阶跃阈值为 0.1 m/s，响应判定比例为 90%。同一消息结构也可用于质心速度，涉及这种车型时应按其速度定义显式配置通道。

显式配置的通道优先于内置映射。未识别的执行器布局需要按协议追加 `analysis.tracking.channels`，否则服务会保留整个 bag 等待重试。

下面只展示配置写法，**不是你车型的默认协议**。只有确认双方 `data[0]` 都代表 m/s 时才适用；如原始单位为 mm/s，使用 `scale: 0.001`。不同类型、索引、齿轮比和轮径换算必须按实际协议填写。

```yaml
analysis:
  tracking:
    channels:
      - name: base_linear
        quantity: linear
        error_threshold: 0.05
        step_threshold: 0.1
        reach_fraction: 0.9
        command:
          - actuator_index: 0
            motor_index: 0
            data_index: 0
            scale: 1
        feedback:
          - actuator_index: 0
            motor_index: 0
            data_index: 0
            scale: 1
```

`command` 和 `feedback` 均支持多个字段加权求和，用于确认后的轮速到整车速度换算。可选 `actuator_type`、`motor_type` 用于核对消息类型。`quantity` 支持 `linear`、`angular`、`motor`；对应统计按通道存储，线速度通道和角速度通道是不同记录。

默认使用 bag 接收时间配对最新的历史指令，超过 `max_pair_gap_seconds` 计为未匹配。只有确认双方 `stamp` 单位为秒且处于同一时钟域，才开启 `use_message_stamp`。

响应时间定义为有效指令阶跃发生后，反馈达到变化量 `reach_fraction` 的首次耗时，最终记录有效阶跃的平均值；没有有效阶跃或未达到阈值时为 NULL，不用两个采样点的时间差冒充响应延迟。

## 现场联调与排错

1. 先核对启动日志。保留原始 bag 的现场应看到 `入库后删除原始bag=false`，再投放车端 bag 的副本。
2. 等待文件稳定后确认日志出现「任务数据入库成功」。备份模式还应有「入库后备份bag成功」，按该行的 `备份=` 字段检查文件。删除模式应有「入库后删除bag成功」。
3. 在离线诊断页选择任务所在日期，检查能否查询到对应车辆、路径和指标。再点击「AI 算法分析」验证报告功能。

| 现场现象 | 检查方式 |
| --- | --- |
| 先显示平台已启动，随即报「无法访问接收目录」或「无法确定接收目录」 | 逐项核对 `inputs.directory` 与 FTP 实际落盘目录。用 `Test-Path -LiteralPath 'D:\Tools\phpstudy_pro\WWW\ftp_data\robot_95' -PathType Container` 检查示例目录，按现场替换路径。若报错路径以 `'` 结尾，检查 YAML 中单引号是否成对。 |
| 设置 `false` 后仍出现「入库后删除bag成功」 | 用 `Ctrl+C` 停止程序。确认现场复制了项目根目录本次构建的新版 exe，确认开关位于 YAML 顶层，并用 `-config` 指定现场文件。重启后先核对启动日志的实际配置值。 |
| 启动报「无法打开前端目录」或缺少 `index.html` | 在配置文件同级放置完整的 `frontend/dist`，包含 `index.html` 和它引用的 `assets`。 |
| 页面可打开，点击 AI 报 `404 page not found` | 核对监听 8090 的后端进程和现场 exe 版本。用同一批构建产物更新后端与 `frontend/dist`，再刷新页面。 |
| AI 提示找不到 Claude 或认证失败 | 在后端运行账号下检查 `claude --version` 和 `claude auth status`。需要时重新登录，或检查 `HEALTH_BAG_CLAUDE_PATH`。 |
| 页面显示「历史基线不足」 | 核对同车、同有向路径及同工况的有效历史任务量。可以调整历史窗口。无异常结果时可选择「全部结果」，对可用指标生成 AI 报告。 |

启用入库后删除时，原始高频采样随源 bag 一起删除。数据库统计无法恢复全部原始时序。

