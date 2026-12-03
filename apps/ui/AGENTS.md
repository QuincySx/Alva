# Shared native presentation
> direct 与 Hub 实际复用的聊天呈现与可信消息控件。

## 地位
产品外观能力，不属于 SDK 或执行 owner；各产品独立装配窗口、诊断和订阅。
## 逻辑
chat 提供状态/消息行/原生控件；modules 提供版本化纯数据 renderer。Inspector 页分类与补充消息适配位于 apps/internal。
## 约束
不得直接或传递依赖 direct、Hub、harness、host 执行或 engine；不得把展示缓存作为耐久会话或模型历史。MyGo 仅允许明确的 chat/modules/kit 包，整个 ui 容器不自动获准；kit 只依赖标准库、MyGo 与自身，chat/modules 与产品依赖 kit，反向禁止。
## 业务域清单
| 路径 | 职责 |
|---|---|
| chat/ | 有界聊天呈现、独立原生输入/消息列表及可选行距/阅读列宽度与对齐、Hub阅读布局与direct输入共用列表锚点和底部浮动跳转 |
| modules/ | 版本化 table/chart renderer 与原文 fallback |
| kit/ | Alva Kit（ADR 0014）：`kit/design.json` 收录设计 Token 和组件清单；图标与 Text/Icon/Button/IconButton/JumpToLatest/Input/TextArea/Field/Select/Checkbox/Switch/Tooltip/Menu，及按设计轴展开变体的画廊；K1 基础、K2 浮层/反馈/布局/数据展示、K3 业务组合块（kit/blocks）；桌面迁移属 K4 |

Kit TreeRow按59系列统一32高、16层级缩进、文件箭头占位、选中强调色与Meta；Input的可选清空动作和EmptyState的图标覆盖仍为产品无关呈现能力。
