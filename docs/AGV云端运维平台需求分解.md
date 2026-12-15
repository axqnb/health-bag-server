# AGV云端运维平台需求分解

# 修订记录

| 版本 | 作者 | 时间 | 说明 |
| --- | --- | --- | --- |
| V1.0 | $\color{#0089FF}{@邹宏睿}$ | 2026-07-06 | 初版 |

# 项目概述

## 项目背景

随着 AGV 在现场规模化部署和长期运行，系统关注点已经从“单次任务能否完成”逐步转向“长期运行是否稳定、是否可诊断、是否可维护”。  
当前现场运行中，常见问题主要体现在以下几个方面：

1.  **问题发现滞后**  
    现场通常在到点异常、停靠偏差、运行不稳定等问题已经影响业务后，才被动介入排查。
    
2.  **问题定位依赖经验**  
    同样是“到点误差变大”，可能来源于车体硬件退化、定位环境变化、路径控制不稳定、地面附着力下降等多个方向，缺乏统一的结构化诊断方法。
    
3.  **多车多环境数据未形成沉淀**  
    现场已经积累了大量运行数据，但更多用于单点问题复盘，尚未形成面向多车、多点位、多场景、多时间维度的云端分析能力。
    
4.  **缺乏长期健康管理机制**  
    当前更偏向“故障后处理”，而不是基于数据进行趋势分析、退化识别、维保建议和预防性维护。
    

因此，有必要建设一套面向现场长期运行的云端平台，将导航质量、车辆状态、环境特征和维保决策统一起来，形成可持续演进的健康运维体系。

## 项目目标

V1 阶段以现有到点误差数据（控制误差、闭环误差、定位误差）为基础，打通从车端到云端的完整数据链路，实现以下三个目标：

1.  数据采得到：车端部署采集节点，按多车、多点位、多时间维度自动上报到点误差数据，采集过程不影响车辆正常运行。
    
2.  数据存得下：多车数据统一存入项目本地服务器，完成入库性能验证，保证服务器性能稳定。
    
3.  数据能诊断：现场数据进行初步分析，得到数据特征，为后续在线数据分析提供基础。
    

# 任务清单

## 车端数据采集

[资料]**需求描述**

需要采集车端必要的数据，其中包含任务信息、导航到点精度、过程控制误差、车辆扭动情况、执行器跟踪情况、定位跳动、伺服情况。

[钉子] **任务清单**

*   [ ] 车端数据采集节点开发，节点需要进行数据的采集和处理。 $\color{#0089FF}{@邹宏睿}$ 
    
    *   导航开始任务时发送topic，结束时发送topic。这样bag过滤就按照这个topic的时间戳进行。只保留每个topic在这些时间戳之内的数据。
        
    *   数据源的每一项内容都要新增rostopic pub
        
    *   伺服功能梳理。进行伺服数据采集功能开发，包含对接精度、执行耗时、伺服错误记录。
        
    *   对录制bag的大小，以及车端性能消耗进行评估。（单核CPU小于10%，标准差小于10%）
        
    *   每一小时，由现场笔记本调用程序拉取录制的bag，然后删除车端bag。
        

:::
[钉子] **设计方案**

**数据采集目标**

| 数据源 | 采集内容 | 来源 | rostopic pub情况 |
| --- | --- | --- | --- |
| 1、任务信息 | 任务起点、终点、运行时间（结束的时候发一次） | 导航模块<br>nav-manager | "nav-manager/mission\_info":<br>{uint32 start\_id uint32 finish\_id float64 start\_timestamp float64 end\_timestamp} |
| 2、导航到点精度（自学习已有） | 1、到点控制误差<br>2、到点闭环误差<br>3、到点定位误差<br>（导航到任务终点之后发）<br>4、到点类型 | 导航模块<br>nav-manager | "nav-manager/nav\_reach\_precision":<br>{PoseError control\_error PoseError Closedloop\_error PoseError locate\_error float64 timestamp <br>int compensation\_type<br>PoseError<br>float64 x float64 y float64 yaw<br>} |
| 3、过程控制误差 | 1、横向误差（大于2cm）<br>2、角度误差（2度）<br>（过程中持续发，50hz）<br>3、定位跳动次数 | 导航模块<br>nav-manager | "nav-manager/process\_control\_error":<br>{float64 control\_error\_y float64 control\_error\_yaw uint32 loc\_jump\_times float64 timestamp<br>} |
| 4、车辆扭动情况（/emma\_odom，已有） | 1、质心角速度<br>（过程中持续发，已有） | 导航模块<br>speed-manager | "/emma\_odom":<br>{geometry\_msgs/Vector3 linear<br>  float64 x<br>  float64 y<br>  float64 z<br>geometry\_msgs/Vector3 angular<br>  float64 x<br>  float64 y<br>  float64 z<br>} |
| 5、执行器跟踪情况<br>(/mux\_vel，已有) | 1、速度下发和反馈的跟踪情况<br>（过程中持续发，已有）<br>jz\_cmd\_feedback(电机反馈) | speed-manager模块、安全模块nav-cheker | “/jz\_cmd\_feedback”:<br>{float64 stamp<br>jdrv\_msgs/MotionActuator\[\] actuators<br>  uint8 type<br>jdrv\_msgs/MotionMotor\[\] motors<br>    uint8 type<br>    float64\[\] data<br>},<br>"/mux\_vel":<br>{float64 stamp<br>jdrv\_msgs/MotionActuator\[\] actuators<br>  uint8 type<br>jdrv\_msgs/MotionMotor\[\] motors<br>    uint8 type<br>    float64\[\] data<br>}, |
| 6、伺服 | 1、伺服对接精度<br>2、伺服执行耗时<br>（任务结束时发 ibvs\_constrained/result）<br>/Pose 最终精度<br>/time\_comsume 总计执行耗时 | 伺服模块 | "/ibvs\_constrained\_action/result":<br>{visual\_servo\_msgs/IbvsConstrainedResult result<br>  int32 tag\_id<br>  int32 vs\_type<br>  float64 time\_comsume<br>  geometry\_msgs/Pose baseToTarget<br>    geometry\_msgs/Point position<br>      float64 x<br>      float64 y<br>      float64 z<br>    geometry\_msgs/Quaternion orientation<br>      float64 x<br>      float64 y<br>      float64 z<br>      float64 w<br>  string json\_string<br>} |

**过滤bag**

### 过程rosbag时间、空间信息

在nav-manager完成到点任务之后，pub出开始结束时间点，以及任务的空间信息。

### 开关配置

在 nav\_manager.yaml 中新增配置块：

```json
health_data_switch: false           # 总开关
```

子项开关：

```json
health_data:
  /nav-manager/mission_info: false      # 过程控制误差
  /nav-manager/nav_reach_precision: false            # 车辆扭动
  /nav-manager/process_control_error: false          # 执行器跟踪
  /emma_odom: false                   # 定位跳动
  /jz_cmd_feedback /mux_vel: false    #执行器跟踪速度
  /ibvs_constrained: false              # 伺服对接
```

需要采集哪项，就把对应的改为 true。

### rosbag截取

车端设置rosbag过滤节点，（1）记录任务空间信息和时间信息 （2）根据任务空间信息和实现信息过滤rosbag内容

### rosbag上传

车端需要定义空闲时开关，使用jzagent进行bag上传到指定服务器（热备或者是主服务器）。

**LFTP方案**

标准的 `curl -T` 在 FTP 协议下对断点续传（`REST` 命令）的支持不够稳健，而 `lftp` 是 Linux 上处理 FTP 续传、网络重试和断线自动重连最强的命令行工具，且命令同样极其简洁。

### 前置准备

需要安装 `lftp` 和 `inotify-tools`：

```bash
# Ubuntu / Debian
sudo apt-get install inotify-tools lftp

# CentOS / RHEL / Fedora
sudo yum install inotify-tools lftp


```
---

### 极简脚本（支持断点续传 + 自动重试）

创建一个脚本（例如 `sync_ftp_resume.sh`）（守护进程）：

```bash
#!/bin/bash

# --- 配置项 ---
WATCH_DIR="/path/to/your/folder"          # 本地监控目录
FTP_HOST="ftp://your_ftp_server"          # FTP 服务器地址
FTP_USER="your_username"                   # FTP 用户名
FTP_PASS="your_password"                   # FTP 密码
REMOTE_DIR="/remote_dir/"                  # FTP 远程路径

# 封装 lftp 上传函数：-c 表示断点续传 (continue)
upload_and_remove() {
    local local_path="$1"
    local filename
    filename=$(basename "$local_path")

    # lftp 参数说明：
    # net:max-retries 20 : 网络断开后最多自动重试 20 次
    # net:reconnect-interval-base 5 : 重试间隔 5 秒
    # put -c : 如果文件已存在且不完整，执行断点续传
    lftp -u "$FTP_USER","$FTP_PASS" "$FTP_HOST" <<EOF
set net:max-retries 20
set net:reconnect-interval-base 5
set net:timeout 10
cd "$REMOTE_DIR" || mkdir -p "$REMOTE_DIR" && cd "$REMOTE_DIR"
put -c "$local_path" -o "$filename"
bye
EOF

    # lftp 执行成功（返回码 0）代表传输完成，此时再删除本地文件
    if [ $? -eq 0 ]; then
        echo "[SUCCESS] Uploaded and removing: $filename"
        rm -f "$local_path"
    else
        echo "[ERROR] Failed to upload: $filename"
    fi
}

export -f upload_and_remove
export WATCH_DIR FTP_HOST FTP_USER FTP_PASS REMOTE_DIR

# --- 1. 先处理历史残留文件 ---
find "$WATCH_DIR" -maxdepth 1 -type f | while read -r filepath; do
    [ -f "$filepath" ] && upload_and_remove "$filepath"
done

# --- 2. 实时监听新文件写入闭合 ---
inotifywait -m -e close_write --format '%w%f' "$WATCH_DIR" | while read -r filepath; do
    if [ -f "$filepath" ]; then
        upload_and_remove "$filepath"
    fi
done
```

### 处理断线与续传问题：

`**put -c**` **机制**： `lftp` 在上传时会先检查远程 FTP 服务器上同名文件的大小。如果是之前传输中断留下的未完整文件，它会自动发送 `REST` 指令从中断的字节位置继续传输，而不是从头开始。

**自动重连（**`**net:max-retries**`**）**： 网络不稳定或短时间断网时，`lftp` 不会立即报错退出，而是在后台自动尝试重新连接并继续上传。

**安全删除**： 只有当 `lftp` 完整传完文件并返回 Exit Code `0` 时，脚本才会触发 `rm -f`。即使断线 10 次，只要最终没传完，本地原文件就会一直保留，下次重试时接着传。

\==

### bag资源情况，数据大小预估：

## 估算前提

ROS1 rosbag，启用 LZ4 压缩。

任务持续时间按 1 小时计算。

第 1、2 项只在任务期间每 5 秒发布一次（0.2 Hz）。

第 3、4、5 项在任务期间以 50 Hz 发布。

第 5 项包含 `/jz_cmd_feedback` 和 `/mux_vel` 两个 topic，二者消息结构及发布频率相同。

第 6 项只在任务期间偶发发布。

“保守估算”包含 rosbag 单条记录头、时间戳、索引等开销；实际容量会受字段取值、LZ4 压缩率和数组长度影响。

## 容量汇总

| 项目 | Topic | 发布频率 | 消息本体估算 | 纯数据量/任务小时 | 保守 Rosbag 估算/任务小时 |
| --- | --- | --- | --- | --- | --- |
| 1 | `nav-manager/mission_info` | 每 5 秒一次 | 24 B/条 | 约 16.9 KiB | < 0.1 MiB |
| 2 | `nav-manager/nav_reach_precision` | 每 5 秒一次 | 约 84 B/条 | 约 59.1 KiB | < 0.2 MiB |
| 3 | `nav-manager/process_control_error` | 50 Hz | 28 B/条 | 约 4.81 MiB | 约 15 MiB |
| 4（已有） | `/emma_odom` | 50 Hz | 48 B/条 | 约 8.24 MiB | 约 10MiB |
| 5（已有） | `/jz_cmd_feedback` + `/mux_vel` | 各 50 Hz | 各约 109 B/条 | 合计约 37.4 MiB | 合计约 20 MiB |
| 6 | `/ibvs_constrained_action/result` | 偶发 | `76 B + json_string 字节数` | 通常 < 0.1 MiB | 通常 < 0.2 MiB |
|  | **合计** |  |  | **约 50.6 MiB** | **约 50 MiB** |

## 存储规划建议

| 任务累计运行时间 | 建议预留容量 |
| --- | --- |
| 1 小时 | 约 100 MiB |
| 10 小时 | 约 1 GiB |
| 20 小时 | 约 2 GiB |
| 24 小时 | 约 2.4 GiB |

> 建议按 **100 MiB/任务小时** 做容量规划。这里的“任务小时”指任务实际运行并发布上述数据的累计时间。
:::

## （分析后）服务器数据储存

[资料]**需求描述**

*   需要将车端采集的数据上传服务器并进行数据库存储。需要测试数据量，保证服务器性能不受影响。
    

[钉子] **任务清单**

*   [ ] 服务器数据库表格设计，数据存储功能开发和自测。 $\color{#0089FF}{@邹宏睿}$ 
    
    *   现场采集服务功能。
        
    
    *   考虑现场使用一台笔记本电脑替代部署lftp。
        
    *   现场笔记本需要考虑所有车上传的总带宽，评测多车场景下bag上传速度。需要保证拉取速度比录制bag速度更快。评估数据量。（需要补充实验？）
        

:::
### 服务器进行bag内容读取和数据库储存

#### （1）公共字段

| id | robot\_id | map\_name | is\_loading |
| --- | --- | --- | --- |
| 编号 | 车辆id | 地图名 | 负载状态 |

#### （2）任务信息

由公共字段+任务部分信息组成

| start\_id | finish\_id | start\_timestamp | end\_timestamp |
| --- | --- | --- | --- |
| 任务起点 | 任务终点 | 任务起始时间 | 任务结束时间 |

#### （3）到点精度信息

由公共字段+到点精度信息组成

| control\_error | locate\_error | closedloop\_error | compensation\_type |
| --- | --- | --- | --- |
| 控制误差 | 定位误差 | 闭环误差 | 到点类型 |

**（4）过程控制误差**

由公共字段+过程控制部分信息组成。

| lateral\_exceed\_count | heading\_exceed\_count | linear\_error | angular\_error | jump\_count |
| --- | --- | --- | --- | --- |
| 横向误差>2cm次数 | 角度误差>2°次数 | 横向误差（均值、最大值、P95分位值） | 角度误差（均值、最大值、P95分位值） | 定位跳动次数 |

#### （5）车辆扭动情况

由公共字段+车辆扭动信息组成。对角速度进行fft分析，得出结论：包括是否发生扭动，扭动次数，质心角速度主频。

| has\_twisting | episode\_count | dominant\_freq | main\_freq\_dominant | twisting\_duration\_total | twisting\_duration\_max |
| --- | --- | --- | --- | --- | --- |
| 是否检测到扭动 | 扭动片段次数 | 质心角速度（均值、最大值） | 主频对应角速度幅值（均值、最大值） | 扭动累计持续时长 | 单次扭动最长持续时长 |

#### （6）执行器跟踪情况

由公共字段+速度下发和反馈部分信息组成。包括超过线速度、角速度超过阈值的次数，以及速度响应延迟。

| speed\_exceed\_count | linear\_speed\_cmd | linear\_speed\_fb | linear\_speed\_error | angular\_speed\_cmd | angular\_speed\_fb | angular\_speed\_error | response\_delay |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 速度跟踪误差 > 阈值 次数（线速度、角速度） | 下发线速度(均值、最大值) | 反馈线速度(均值、最大值) | 线速度跟踪误差（均值、最大值、P95） | 下发角速度(均值、最大值) | 反馈角速度(均值、最大值) | 角速度跟踪误差（均值、最大值、P95） | 速度响应延迟（均值、最大值） |

#### （7）伺服对接情况

| servo\_error | servo\_duration |
| --- | --- |
| 伺服到点精度 | 伺服执行总耗时 |
:::

## 数据分析和离线诊断

[资料]**需求描述**

*   对采集到的数据进行初步分析，包含机器学习、ai算法分析，得到数据特征，并制定离线诊断规则，为后续在线诊断做准备。
    
*   第一阶段，数据在车端不做阈值判定和预处理，全量进行采集。离线诊断程序先进行数据分布的判断，然后确定各项指标的异常阈值。根据异常阈值情况，可以给出初步的时间、空间、多车情况结论。（判断会不会有一些帮助判断）
    

[钉子] **任务清单**

*   [ ] 数据分析，尝试找出一些诊断相关内容。 $\color{#0089FF}{@邹宏睿}$ 
    
    *   对时间、空间，进行数值趋势分析和展示。体现出异常情况和趋势。
        
    *   多车数据对照分析。
        
    *   统计出数据的特征即可。（指定的车、某些时间空间，出现与之前数据特征不一致的情况，是否能提取出来）
        

:::
[钉子] **方案设计**

## 方案目标

第一阶段基于采集到的任务、导航、定位、执行器和伺服数据，完成数据分布分析、健康基线建立、异常检测和趋势识别，为后续在线诊断提供指标、阈值和算法依据。

当前阶段只输出异常现象和排查方向，不直接判断零部件故障，不承诺固定预警时间。

## 分析维度

以单次任务为最小分析单元，按照以下维度进行聚合分析：

时间：小时、天、周及滑动窗口；

空间：地图、区域、路径、起点和终点；

车辆：单车历史变化及相同场景下的多车对比；

场景：载荷、任务类型、软件版本和速度区间。

## 分析指标与算法

| 分析对象 | 核心指标 | 分析方法 | 输出结果 |
| --- | --- | --- | --- |
| 过程控制误差 | 横向/角度误差均值、P95、最大值、超限率 | 分位数、EWMA、CUSUM | 路径控制异常及持续漂移 |
| 执行器跟踪 | 指令反馈误差 MAE、P95、响应延迟、超限率 | EWMA、CUSUM、变化点检测 | 执行器跟踪性能异常 |
| 到点精度 | X/Y/Yaw 误差、距离误差 P50/P95、多车离散度 | 历史基线、多车对比、变化点检测 | 车辆或点位到点质量异常 |
| 车辆扭动 | 单位时间扭动次数、持续时间、主频和幅值 | 趋势分析、Isolation Forest | 扭动频率或强度异常 |
| 定位跳动 | 单位时间跳动次数、幅值 P95、跳动间隔 | 阈值检测、变化点检测 | 定位稳定性异常 |
| 伺服对接 | 对接误差、执行耗时、重试率 | 分布对比、异常检测 | 伺服精度或效率异常 |

## 算法选择

使用中位数、MAD 和 P95 建立不同车辆、路径和载荷下的健康基线；

使用 EWMA 和 CUSUM 检测持续的小幅漂移；

使用 Isolation Forest 识别多个指标组合形成的异常任务；

使用 PELT 进行离线变化点检测，识别异常开始时间；

积累维修和故障标签后，再评估故障分类和退化预测模型。

滑动窗口暂对比 3 天、7 天和 14 天效果，根据误报率和异常发现时间选择，不预先固定为 7 天。

## 分析流程

```text
原始数据检查
    ↓
生成任务级特征
    ↓
按时间、空间、车辆和场景分组
    ↓
建立正常数据基线
    ↓
规则检测与机器学习算法对比
    ↓
工程人员复核异常
    ↓
沉淀离线诊断规则

```

## 输出内容

每条诊断结果包含：

异常车辆、路径和时间范围；

当前指标、历史基线及变化幅度；

异常类型和持续时间；

相关任务及趋势图；

可能的排查方向；

建议继续观察、现场检查或研发介入。
:::

# 软件版本

基于2403开发。

B项目现有版本：

![259b2ae864d796445872d9fcf21b672d.png](https://alidocs.oss-cn-zhangjiakou.aliyuncs.com/res/WgZOZA8kgrv5QqLX/img/a807bb14-9d3e-4ef5-849c-64a759d5818d.png)

# 项目计划

*   需求分解： 2026-07-28 
    
*   测试用例评审： 2026-08-04 
    
*   软件功能交付： 2026-09-04 
    
*   测试完成时间： 2026-09-13 
    
*   验收时间： 2026-09-20 
    

# 相关人员

*   项目经理： $\color{#0089FF}{@王磊}$ 
    
*   产品经理： $\color{#0089FF}{@祝雄杰}$  $\color{#0089FF}{@韩斌(韩 斌)}$ 
    
*   软件技术经理： $\color{#0089FF}{@伍浩贤}$ 
    
*   研发工程师： $\color{#0089FF}{@邹宏睿}$  $\color{#0089FF}{@吴兴盛(大圣)}$ 
    
*   测试：