# ThingsPanel Pantabox local (P037)
TP-819-v2 免费独立服务插件，INRO Pantabox 旧版局域网 REST API，只读，SDK v1.1.0。一个设备绑定对应同一设备的多个 GET 请求，已有 HTTP poll 单 endpoint 配置不能完成同一采样组的状态/使能/功率聚合，因此复用 SDK 生命周期而非重复通用驱动。无充电启停、限流、写入、设备设置或云服务。

**厂商已公告停止 PANTABOX 云/App 支持并停止更新，WLAN 访问功能也可能受影响。仅适用于已经授权、现有本地 API 确认可达的存量设备。禁止为了接入而恢复出厂、移除认证、改写充电配置或创建控制型配置。请先确认存量设备的本地 API 可达性；不建议新采购或将此插件当保修/安全支持。** 参考厂商[支持终止公告](https://www.pantabox.de/der-pantabox-support-endet/)及[2023 年 EVCC 配置手册](https://www.pantabox.de/wp-content/uploads/2024/07/Anleitung_EVCC_DE_D10017113.pdf)第6、7页。

## 配置/安装

正式签名目录按需安装；运营方须明确填写 `PANTABOX_ALLOWED_CIDRS`，仅允许获授权的设备/API 目标 CIDR，无默认值，禁止 IPv4/IPv6 `/0`、管理及云元数据网段。正式镜像以非 root（UID:GID 65534:65534）运行，绑定状态每 10 秒同步，与设备采集周期独立。
- 以真实设备现有获授权的本地网络 IP 或固定域名为 endpoint（HTTP(S) origin，不含路径/查询/凭据）。明确管理员许可的 IP/CIDR 设置环境 PANTABOX_ALLOWED_CIDRS；managed mode 必需，不允许 /0，拒绝重定向、link-local、DNS 混合越界地址，HTTPS 使用系统证书验证。厂商文档仅描述无额外认证的旧本地 API；不猜测 Basic/Bearer/Digest，不接受额外凭据。HTTP 没有传输加密，仅适合受信、已隔离的网络。设备返回401/403则停止该采样，不绕过认证。
- device_key 必须填入运营人员确认的固定资产编号（字母数字及 ._:-）。源 API 无已证实的硬件序列号接口：身份为规范化 endpoint + 资产编号 hash，发现返回同一原始 remote_id 和 device_number。不冒充厂家硬件 UID，IP/主机或资产编号变化须重新确认绑定；同 endpoint 被替换成另一台机器须管理员手工核对。
- interval_seconds 5–3600默认15，timeout_seconds 2–30默认10，整个采样组超时，不是每请求单独计时。先采状态、使能、功率，全部有效才发布；这是同一采集观察，不宣称设备端同步原子快照。失败不上报假零，MQTT 状态 offline，退避并重连。可选 read_max_current=true 开启上游已读诊断 /api/charger/maxcurrent，未知固件不要启用，默认不读。
- 编译 go build ./... 或本地 docker build -t local/pantabox:1.0.0 . 。按 Kit service-go 标准安装，真实平台需签名目录（示例 image_id 占位符不能直接安装）。管理端注入 TP_PLUGIN_RUNTIME_TOKEN、CONNECTOR_SERVICE_IDENTIFIER=pantabox-local、CONNECTOR_INSTANCE_ID、THINGSPANEL_BACKEND_URL、TP_MQTT_BROKER；健康端口9001，/health。
- 每个绑定独立 MQTT 凭证会话，设备配置优先从 access voucher 获取；protocol_config 只允许保留原始身份，不覆盖接入地址。SDK reconcile 轮询默认60秒，解绑终止采集。无真实凭据写入 docs、模型、发现或日志。

|GET路径|源字段|遥测|
|---|---|---|
|/api/charger/state|state 字符串 A–F|cp_state；cp_state_code 为插件枚举 A=0…F=5，不是厂家数值字段|
|/api/charger/enabled|enabled 数字字符串或数值整数|enabled_raw、enabled（>0）；零为真实禁用状态，不代表断线|
|/api/meter/power|power 数字字符串或数值|active_power_w 有符号 W；原符号不推断进出口|
|/api/charger/maxcurrent （可选）|maxcurrent 数字字符串或整数|configured_max_current_a，设置上限读回，不代表实际电流|
|采集器|UTC时间|observed_at，非设备时钟|
源字段缺失、null、非法/非有限数、重复 JSON key、异常响应、部分读取失败均拒绝。不推算电量、相电流、温度或车辆身份。

## 测试及权利
开发验证记录见 [docs/acceptance.md](docs/acceptance.md)，厂商接口来源见 [docs/source-evidence.json](docs/source-evidence.json)。存量设备仍须符合上文厂商支持终止条件。
独立实现厂商只读协议，复用 ThingsPanel Kit SDK/P059 第一方生命周期，不使用 evcc 控制代码。SDK v1.1.0 的授权原文、相应第三方模块及 Go 许可均保留于 licenses/。第一方免费基础代码经权利人明确授予 Apache-2.0；仅限 ThingsPanel 自有部分，见 [LICENSE_SCOPE.md](LICENSE_SCOPE.md)。

### 许可证及技术参考
第一方 Apache-2.0 授权见 [LICENSE_SCOPE.md](LICENSE_SCOPE.md)。实际设备兼容性需按现场核对；完整技术记录见 [验收记录](docs/acceptance.md)。
