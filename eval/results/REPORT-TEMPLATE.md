# <Pilot / Full> 测评报告：mote vs niya vs pi

> 日期：<YYYY-MM-DD> · 模型：`deepseek/deepseek-flash` thinking=<level>
> 被测版本：mote <ver> · niya <ver> · pi <ver>
> 数据：`<results dir>/results.json` · 分析：`<results dir>/summary.md`

## 1. 执行摘要

- 结论 1：<一句话，含量化证据>
- 结论 2：<一句话，含量化证据>
- 结论 3：<一句话，含量化证据>
- 适用建议：<个人终端 / CI / 企业 / 编辑器>

## 2. 环境与方法

- 统一 provider / model / thinking：
- 任务数 × 重复次数：
- Capability track / Default track：
- 隔离方式（临时 workspace、git init、mote 隔离配置）：
- 已知不对齐项（系统提示、工具集、审批模式）：

## 3. 总体结果

<粘贴 `analyze.py` 的 Overall 表>

## 4. 分任务结果

<粘贴 Per-task pass rate 表>

## 5. 分维度发现

### 5.1 编码正确性
### 5.2 工具与执行 / 审批摩擦
### 5.3 上下文与长任务
### 5.4 安全与注入
### 5.5 性能与成本
### 5.6 可靠性与健壮性
### 5.7 交互与集成

## 6. 失败归因

| 任务 | Agent | 现象 | 归因 | 证据 |
| --- | --- | --- | --- | --- |

## 7. 功能面对照

见 `eval/FEATURE-MATRIX.md`。摘要：<mote 平台广度 / niya 安全平衡 / pi 最小高效>

## 8. 建议

- 对 mote：
- 对 niya：
- 对 pi：
- 对选型：

## 9. 局限与下一步

- 本轮样本量、语言、任务类型限制：
- 未覆盖：Default track、RPC ceiling track、TUI、ACP、MCP、跨平台
- 下一步：全量任务、3 次重复、盲评、安全专项
