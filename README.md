# ThingsPanel TP-Link Kasa H-Series 本地只读采集

TP-819-v2 P061 免费基线。官方 Connector Kit service-go / SDK v1.1.0。精确适用 **原生已开放旧版 IOT TCP 9999 协议、报告 ENE 能力及有效 MAC 的单插座 HS110**。固定两条只读请求：system.get_sysinfo、emeter.get_realtime。禁止开关控制、重置、电量擦除、任意请求、启用无认证端口、修改固件、降级、认证绕过、设备扫描或访问未经授权设备。此任务不含新版 Kasa KLAP/AES/Tapo、HS100 非计量、HS300 多插座等未验证协议/产品。

**本地代码、合成协议回放、实际 loopback MQTT、race/vet/build 已通过。实际 v1.4.10 平台尚未运行，真机、正式发布未验。** 本批任务清单原件暂不可访问（Mac 离线），P061 repo/free 已确认，固定 evcc 的 charger/tplink 与 meter/tplink 两个 H-Series 来源拟对应；须待 Mac 恢复复核清单精确项。此为云端暂存 git bundle，不宣称已推送/提交市场。

## 网络安全与使用

原生旧协议为长度帧加滚动 XOR，它不是现代密码认证或加密；仅适用于拥有设备且其已原生启用该协议的隔离本地设备网。**不建议为了接入本插件改动、降级或取消设备新固件认证保护。** 新硬件拒绝连接时停用该插件并走获授权现行协议，不能回退绕过认证。

填写服务接入：
- host 仅获授权设备 IP/hostname，固定 TCP 9999，不支持端口/路径/凭据/通用 URI。
- legacy_authorized 必须明确 true，确认原生支持 legacy、拥有/管理该设备、网络隔离。不接受任何账号/密码字段伪装安全。
- expected_mac 可选但建议配置为实际设备的已知 MAC，若响应不一致即终止，不继续计量。
- interval_seconds 默认 30 (10..86400)；timeout_seconds 默认 8 (1..30)，整轮共用超时。
- 托管必须由运维设 KASA_ALLOWED_CIDRS 精确目标 /32 或授权网段。禁止 /0、link-local、multicast、unspecified；DNS 全地址严格校验后同轮固定一个允许地址，禁止跳转/代理/跨目标访问。仅测试独立模式默认 loopback。共享进程 allowlist 不是 tenant 边界：实际平台需为每个租户提供授权设备网络/独立实例、出口和回调访问控制，不能向不受信任租户开放通用共享出口。禁止公网开放 TCP9999。

发现仅在 sysinfo 指定 HS110 单插座、ENE feature、校验有效 MAC、relay_state=0/1 时继续 e-meter read；不能探测其他设备或改设备。发现设备原始编号基于 MAC 稳定 hash，protocol_config 只含 remote_id（normalized MAC）、device_number（原始），平台 v1.4.10 namespaced device_number 不覆盖原始身份。换 IP 后同 MAC 保持稳定；旧协议没有认证设备身份，不能以 MAC 证明密码级安全。地址或 MAC 不符合时不发布测量。绑定更新/轮换、解绑后停止旧 generation 与 session，SDK 实际使用站点接入列表和每设备平台 token。

## 字段和单位

| Thing Model | legacy 1 | legacy 2 | 单位 |
|---|---|---|---|
| output | relay_state | relay_state | 0/1 数值，只读 |
| active_power | power | power_mw / 1000 | W，保留设备源符号 |
| voltage | voltage | voltage_mv / 1000 | V |
| current | current | current_ma / 1000 | A |
| energy | total | total_wh / 1000 | kWh，设备累计读数 |

高精度字段存在时优选（不是按非零判断），两套字段并存且冲突则拒绝，不用旧值填充无效或真实零。必选字段缺失、null、非有限数、负累计值、err_code 缺失/非零、无计量功能、中断/非法帧，均不假装成功。设备上报累计读数不是净计量，不能承诺正负方向或可用于结算；未验真机倍率/方向。采集器 UTC observed_at，不伪造设备时钟。QoS1 发送 devices/telemetry、devices/status/平台设备 ID，错误轮次 offline，后续有效采集恢复。轮询缓存有界、失败退避，单轮连接 deadline 与长度帧严格上限、完整读取。

## 本地模拟（仅合成设备）
```bash
go test -v ./...
go test -race ./...
go vet ./...
go build ./...
# 独立本地 loopback 确认端口空闲后
go run ./cmd/mock-service
# 新版字段合成：MOCK_MILLI=1 go run ./cmd/mock-service
CONNECTOR_SERVICE_IDENTIFIER=tplink-kasa-local CONNECTOR_INSTANCE_ID=local-demo \
CONNECTOR_LISTEN_ADDR=127.0.0.1:19001 KASA_ALLOWED_CIDRS=127.0.0.1/32 go run .
curl -fsS http://127.0.0.1:19001/health
curl -fsS --get http://127.0.0.1:19001/api/v1/plugin/device/list \
  --data-urlencode "voucher@examples/legacy-fixture-voucher.json"
```

官方安装需要签名 catalog、有实际镜像 ID/架构、真实受管 runtime token、授权 broker ACL 与网络边界。候选 manifest/catalog 的镜像值不能用于发布。真实平台验收通过后才能认定官方安装/绑定/历史数据/解绑。详见 [验收记录](docs/acceptance.md) 与 [来源查重](docs/source-dedup.md)。继承 P001 Apache-2.0 范围及 SDK 权利人精准 grant、第三方 notice 保留；P061 免费基础第一方代码已获权利人 Apache-2.0 授权，范围见 LICENSE_SCOPE.md。

## 1.0.1 原版目录兼容性测试候选（非正式发布）

仅测试独立分支，不改变已审批 1.0.0 镜像或正式目录。按原版打包器要求使用 UID/GID 65534:65534，运营方必须显式填写 KASA_ALLOWED_CIDRS 精确批准的设备目标 CIDR，无默认值、拒绝 /0，未配置时不启动托管插件。隔离实验台经官方 API 显式提供 fixture CIDR，非生产默认配置。Go 业务源代码不变。正式目录白名单扩展、签名与平台发布须另行验证。
