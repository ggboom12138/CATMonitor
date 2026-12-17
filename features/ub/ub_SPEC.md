# UB (Unified Bus) 采集部件规格说明书

> **文档定位**:本文档是 UB 采集部件的功能规格,描述采集哪些指标、怎么采集、怎么判断异常。
> 基于 ubctl 工具源码分析 + 鲲鹏超节点测试环境实际输出(2026-12-17)。

## 1. 概述

UB (Unified Bus) 是华为鲲鹏超节点架构中的高速互连总线,用于将多台计算节点的内存池化为一个统一地址空间。CATMonitor 通过执行 `ubctl` 命令行工具采集 UB 互连的健康与性能指标。

### 1.1 依赖

| 组件 | 说明 |
|---|---|
| `ubctl` | 用户态 CLI 工具(HiSilicon 提供,root 权限) |
| `/dev/fwctl/fwctlNN` | 内核设备文件(需加载 `ubase.ko` + `fwctl.ko` + `ub_fwctl.ko`) |

### 1.2 采集架构

```
CATMonitor daemon (UB Collector)
    ↓ exec
ubctl 命令(4 个子命令)
    ↓ ioctl
/dev/fwctl/fwctlNN
    ↓ cmdq
UB 硬件寄存器
```

### 1.3 降级策略

`ubctl` 不存在或 `/dev/fwctl/` 缺失时,采集器返回空列表(不报错),不影响其他部件采集。

---

## 2. 可采集指标完整清单

### 2.1 已实现(一期)

| 指标 | 采集命令 | 原始字段 | 类型 | 单位 |
|---|---|---|---|---|
| `ub_link_status` | `ubctl ls` | `link_status` | Gauge(0/1) | - |

**标签**:`{chip_id, die_id, port_id}`

---

### 2.2 错误/健康类(来自 `dl -f pkt_stats`)

**采集命令**(每端口一次):
```bash
ubctl -c ${chip_id} -d ${die_id} -m dl -p ${port_id} -f pkt_stats
```

| 指标 | 原始字段 | 实测值 | 单位 | 异常判断 |
|---|---|---|---|---|
| `ub_crc_errors` | `crc_error_sum` | 0x16457 (91223) | 次 | **增量检测**:两次采集间值增长 → 信号质量劣化,持续告警 |
| `ub_retry_requests` | `retry_req_sum` | 0x84 (132) | 次 | **增量检测**:持续增长 → 链路不稳定 |
| `ub_retry_acks` | `retry_ack_sum` | 0x2 (2) | 次 | 与 retry_requests 配合:ack/req 比例失衡 → 重试失败 |
| `ub_phy_reinit_count` | `phy_reinit_cnt` | 0x82 (130) | 次 | **增量检测**:每次增长 = 链路断开重连,严重告警 |
| `ub_illegal_flit` | `illegal_flit` | 0x0 (0) | 次 | **非零即异常**:协议违规 |
| `ub_buffer_overflow` | `buf_ouf` | 0x0 (0) | 次 | **非零即异常**:资源耗尽 |
| `ub_credit_overflow` | `crd_ouf` | 0x0 (0) | 次 | **非零即异常**:流控异常 |
| `ub_ack_overflow` | `ack_ouf` | 0x0 (0) | 次 | **非零即异常** |
| `ub_lsm_abort` | `lrsm_into_abort` | 0x0 (0) | 次 | **非零即异常**:链路状态机 abort,链路可能已死 |
| `ub_fec_errors` | `port_fec_err` | 0x0 (0) | 次 | **非零即异常**:FEC 纠错失败,信号极差 |
| `ub_deskew_overflow` | `port_deskew_overflow` | 0x0 (0) | 次 | **非零即异常** |
| `ub_am_loss` | `port_am_loss` | 0x0 (0) | 次 | **非零即异常** |
| `ub_linkdown_count` | `st_dl2mac_link_down` | 0x0 (0) | 次 | **增量检测**:增长 = 链路曾断开 |
| `ub_rx_err_packets` | `pfa_dfx_rx_err_pkt_in_cnt` | 0x0 (0) | 次 | **非零即异常**:收到错误包 |

**标签**:`{chip_id, die_id, port_id}`

---

### 2.3 吞吐/性能类(来自 `dl -f pkt_stats`,同一条命令)

| 指标 | 原始字段 | 实测值 | 单位 | 异常判断 |
|---|---|---|---|---|
| `ub_tx_packets` | `tx_busi_pkt_num` | 0x36f6c11f6 | 个 | **速率骤降**:差分速率突然归零或下降 >50% → 业务中断 |
| `ub_rx_packets` | `rx_busi_pkt_num` | 0x36f6c2063 | 个 | 同上 |
| `ub_tx_flits` | `tx_busi_flit_num` | 0x2bb3f2212d6 | 个 | 同 packets,更细粒度 |
| `ub_rx_flits` | `rx_busi_flit_num` | 0x2e2253e3d6 | 个 | 同上 |
| `ub_tx_ctrl_packets` | `tx_ctrl_pkt_num` | 0x52f3e1eef | 个 | 控制包占比突增 → 链路反复重协商 |
| `ub_rx_ctrl_packets` | `rx_ctrl_pkt_num` | 0x1adc311bb7 | 个 | 同上 |
| `ub_credit_stall` | `link_layer_credit_stall` | 0x0 (0) | 次 | **非零即异常**:拥塞,数据流不动 |
| `ub_retry_buff_full` | `retry_buff_full` | 0x0 (0) | 次 | **非零即异常**:严重拥塞 |

**标签**:`{chip_id, die_id, port_id}`

**注意**:以上均为累计计数器(Counter,单调递增),展示层需做差分计算速率。

---

### 2.4 链路状态细节(来自 `dl -f link_status`)

**采集命令**:
```bash
ubctl -c ${chip_id} -d ${die_id} -m dl -p ${port_id} -f link_status
```

| 指标 | 原始字段 | 实测值 | 单位 | 异常判断 |
|---|---|---|---|---|
| `ub_link_state` | `link_state` | 0x1 (1) | 状态码 | 值 = 0 → down,立即告警 |
| `ub_link_width` | `cur_rx_link_wid` | 0x4 (4) | lane | 低于配置值(如配 X4 实际 X2)→ 降级告警 |
| `ub_link_speed` | `cur_link_speed` | 0x8 (8) | 速率码 | 低于额定 → 性能降级告警 |
| `ub_lstm_state` | `lstm_state` | 0xa (10) | 状态码 | 非正常工作态 → 链路训练异常 |

**标签**:`{chip_id, die_id, port_id}`

---

### 2.5 ECC 硬件错误(来自 `ecc_2b`)

**采集命令**:
```bash
ubctl -c ${chip_id} -d ${die_id} -m ecc_2b -p ${port_id}
```

| 指标 | 计算方式 | 实测值 | 单位 | 异常判断 |
|---|---|---|---|---|
| `ub_ecc_2b_error_modules` | 统计非零 `_addr` 字段个数 | 8 | 个 | **非零即异常**:2bit ECC 不可纠正,硬件故障前兆,最高级别告警 |

**标签**:`{chip_id, die_id, port_id}`

非零字段明细(测试环境实测):

| 原始字段 | 实测值 | 十进制 |
|---|---|---|
| `mar_ram_ecc_2b_addr` | 0x1f2 | 498 |
| `mrd_mb_ram_ecc_2b_addr` | 0x69 | 105 |
| `mrd_rdata_ram_ecc_2b_addr` | 0x15 | 21 |
| `eip_int_ram_ecc_2b_addr` | 0x9 | 9 |
| `eip_db_ram_ecc_2b_addr` | 0x9 | 9 |
| `eip_ba_ram_ecc_2b_addr` | 0x9 | 9 |
| `tom_fifo_inf_ram_ecc_2b_addr` | 0x27 | 39 |
| `tom_rd_data_ram_ecc_2b_addr` | 0x18 | 24 |

**待确认**:这些 `_addr` 字段是"错误发生的地址"还是"累计错误次数"——需通过间隔时间两次采集对比验证(值变大 = 计数器;值不变 = 地址)。

---

### 2.6 其他模块(后续扩展)

| 模块 | 采集命令 | 可采指标 | 优先级 |
|---|---|---|---|
| BA 包统计 | `ubctl -c X -d Y -m ba -p Z -f pkt_stats` | Bus Adapter 层包统计 | 中 |
| BA ICRC | `ubctl -c X -d Y -m ba -p Z -f icrc` | ICRC 校验错误 | 中 |
| NL 异常 | `ubctl -c X -d Y -m nl -p Z -f abn_stats` | 网络链路层异常 | 中 |
| TA 异常 | `ubctl -c X -d Y -m ta -f abn_stats` | 事务层异常 | 中 |
| TP 异常 | `ubctl -c X -d Y -m tp -f abn_stats` | 传输层异常 | 中 |
| TP RRP | `ubctl -c X -d Y -m tp -f rrp_err` | RRP 错误 | 低 |
| 固件版本 | `ubctl -c X -d Y -m fw_version` | 固件版本号(静态) | 低 |
| 端口配置 | `ubctl -c X -d Y -m port_info -p Z` | FEC 模式/速率/lane(静态) | 低 |
| UPA 包统计 | `ubctl -c X -d Y -m upa -f pkt_stats -u 0 -p Z` | UPA 包统计 | 低 |

---

## 3. 异常判断方法论

### 3.1 判断方式分类

| 判断方式 | 适用指标 | 逻辑 | 告警级别 |
|---|---|---|---|
| **非零即异常** | illegal_flit、fec_errors、ecc_2b、lsm_abort、credit_stall 等 14 个"应为零"指标 | 值 ≠ 0 → 异常 | 🔴 严重(特别是 ECC) |
| **增量检测** | crc_errors、retry_requests、phy_reinit_count、linkdown_count 等累计计数器 | (当前值 − 上次值) > 0 → 正在出错 | 🟡 中等(看增量速率) |
| **值为零即异常** | link_status、link_state | 值 = 0 → 链路断开 | 🔴 严重 |
| **低于预期** | link_width、link_speed | 实际值 < 配置值 → 降级 | 🟡 中等 |
| **速率骤降** | tx/rx_packets、tx/rx_flits | 差分速率下降 >50% 或归零 | 🟡 中等 |

### 3.2 增量检测说明

累计计数器(CRC 错误、重试次数等)只增不减,绝对值本身不能直接判断异常(历史累计值可能很大)。需要:
1. 每次采集记录上次值
2. 计算 delta = 当前值 - 上次值
3. delta > 0 → 正在出错
4. delta 持续增长 → 活跃问题,需告警

在 health 评分中的扣分规则应基于 delta 而非绝对值。

---

## 4. 采集实现说明

### 4.1 命令调用汇总

| 命令 | 获得指标数 | 每轮采集次数(2 设备 × 4 端口) |
|---|---|---|
| `ubctl ls` | 1(link_status) | 1 次 |
| `ubctl -c X -d Y -m dl -p Z -f pkt_stats` | 22(14 错误 + 8 吞吐) | 8 次 |
| `ubctl -c X -d Y -m dl -p Z -f link_status` | 4 | 8 次 |
| `ubctl -c X -d Y -m ecc_2b -p Z` | 1 | 8 次 |
| **合计** | **28 个指标** | **25 次 subprocess/轮** |

### 4.2 输出解析

ubctl 输出为 `key: value` 格式,十六进制值(如 `0x16457`),需解析为十进制数值。解析器按行扫描,匹配 key 前缀提取值。

### 4.3 测试环境健康状况(2026-12-17 实测)

| 发现 | 严重度 |
|---|---|
| CRC 错误 91223 次(0x16457) | 🟡 信号质量差,持续劣化 |
| 物理层重初始化 130 次(0x82) | 🟡 链路曾反复断开重连 |
| 2bit ECC 错误 8 个模块非零 | 🔴 **硬件故障前兆,最值得关注** |
| 2 个端口 down(0x6, 0x7) | 🟡 端口未使用或链路断开 |
| 协议层违规指标全为 0 | ✅ 无 illegal_flit、无拥塞、无 overflow |

---

## 5. 文件结构

```
internal/collectors/ub/
  ub.go          # 采集器(执行 ubctl + 解析 + 输出 Metric)
  ub_test.go     # 解析测试(用实际硬件输出做 fixture)
features/ub/
  ub_SPEC.md     # 本文档
```

---

## 6. 后续扩展方向

1. **第二批指标**:`ub_ecc_2b_errors` + `ub_credit_stall` + `ub_illegal_flit`(从 pkt_stats + ecc_2b 补充)
2. **第三批指标**:`ub_link_width` + `ub_link_speed`(需 link_status 命令)
3. **Health 评分集成**:link down / CRC 增长 / ECC 非零 → 扣分规则
4. **Console 展示**:UB tab + 趋势图(累计计数器需差分画速率)
5. **同侪对比**:跨节点 UB 指标对比(同分组内谁的 UB 异常)
