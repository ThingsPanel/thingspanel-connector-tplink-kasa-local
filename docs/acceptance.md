# TP-819-v2 P061 本地验收记录

| 交付阶段 | 状态 |
|---|---|
| 本地代码/配置/使用说明/候选安装 | 完成，暂存云端 git bundle，Mac 原始清单待复核 |
| 真实 TCP wire 合成回放、SDK mock、loopback MQTT | PASS |
| 官方 ThingsPanel v1.4.10 | CI harness 已准备，未执行（GitHub cloud 无授权），不标通过 |
| HS110 真机/固件 | 待验（两种合成字段布局非真机抓包） |
| 资源中心/镜像 | 未发布，无提交、版本审批号 |

7 Go tests，真实 loopback TCP request/response 两种旧型号计量字段 schema、碎片帧/长度与短帧、严格 err_code 和 EMS feature、不同设备 MAC、拒绝多插座/非验证型号、不当授权与未允许目的地址、真实零与倍率/负符号、错误恢复、SDK HTTP form/discovery/command 拒绝、fake management SDK authenticated POST、绑定/凭据轮换/解绑 generation 防旧数据、真实 loopback Mosquitto QoS1 telemetry status。无真实设备探测、控制或认证尝试。race/vet/build/cross Linux amd64/arm64，见 test-results。真实 v1.4.10 按原版 Agent enabled + 真实租户 API 发现/绑定/current/history/online/unbind 各布局完整验收。不得把此合成通过冒充真机或正式发布。仅 HS110 ENE legacy 原生协议，其他机型和安全认证路径待核权和独立开发。

## 2026-12-28 Mac 恢复后复核

原任务清单 TP-819-v2 已逐条核实，此仓的两项来源、编号、免费策略及仓名均一致。已认证 GitHub 组织仓清单及开放 PR 查询、公开资源中心关键词复核均无重复；本机项目目录恢复前无同名项目。全新独立 checkout 核验 bundle SHA256，go test ./... 与 go vet ./... 均通过。当前仅只读 meter 功能，charger/curtailer 控制明确待办；无真机或正式发布验收。
