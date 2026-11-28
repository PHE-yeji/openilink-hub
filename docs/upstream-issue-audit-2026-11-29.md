# 上游开放 Issue 核实与优先级（2026-11-29）

范围：`openilink/openilink-hub` 当日 API 返回的全部 17 个开放 issue，以及可用评论；修复目标仅为 `PHE-yeji/openilink-hub`。基线为 fork `615cfaa`。优先级按安全、消息可用性和可复现性排列，开放状态不代表 fork 仍存在同一缺陷。

| 优先级 | 上游 issue | 核实结果和处理 |
| --- | --- | --- |
| P0 已修 | [#274 App SSRF](https://github.com/openilink/openilink-hub/issues/274) | fork PR2 已让安装回调、验证、投递及媒体经过 DNS/IP 校验、禁重定向客户端；私网需要运营者精确 host:port 白名单。现有回归继续作为必过门槛。 |
| P0 已修 | [#272 跨租户覆盖工具](https://github.com/openilink/openilink-hub/issues/272) | 已读取外链完整技术报告。报告入口 `PUT /bot/v1/app/tools` 及另一工具入口在 fork PR3 中都只写当前安装，发现/执行统一使用 effective tools；隔离回归保留。 |
| P1 本轮 | [#265 重绑定后无入站](https://github.com/openilink/openilink-hub/issues/265) | 已复现并修复四条 QR 重绑定路径复用内存旧游标，以及轮询超时将旧游标回写数据库；同时修复 HTTP 重连结束就取消监听、启动失败仍假成功/假在线。18个子例验证。真实 iLink 投递/资格仍需账号侧证据，不声称全部上游症状已消失。 |
| P2 本轮 | [#271 换行](https://github.com/openilink/openilink-hub/issues/271) | 分别验证 markdown stripping 与 SDK 出站请求。只修复可证明的文本破坏，不全局翻倍换行；Windows 微信客户端视觉行为未作实体测试。 |
| P2 本轮 | [#258 多安装和连接方式](https://github.com/openilink/openilink-hub/issues/258) | 数据库/安装 API 支持同 App 多实例，但账号页“已安装”替代了按钮，阻断第二次安装；恢复“安装另一个”入口。WebSocket 模板和开发文档已有，客户端上下线通知仍属新需求。 |
| P1 已修/剩余需求 | [#260 工具冲突及多模型](https://github.com/openilink/openilink-hub/issues/260) | fork PR3 处理有效工具隔离和歧义命令，PR1 恢复会话；Bot 模型名选择已存在。独立 API 地址/密钥和按模态选择服务仍为功能需求，本轮不声称完成。 |
| P2 已修 | [#259 当前时间](https://github.com/openilink/openilink-hub/issues/259) | fork PR1 已在每次 AI 请求注入当前 UTC 时间，保留系统提示词，已有确定性回归。 |
| P2 外部运维 | [#273 官方站点526](https://github.com/openilink/openilink-hub/issues/273) | 上游站点源站证书/Cloudflare 配置，不在 fork 的代码或运维权限内；未修改 TLS 验证或网络配置来规避。 |
| P2 其他仓库 | [#254 飞书凭证交换](https://github.com/openilink/openilink-hub/issues/254) | 维护者评论定位到 openilink-app-lark 的 OAuth 异常，并指向该仓库 PR1；Hub 无具体可复现请求/日志，不能冒充在 Hub 内解决飞书端故障。 |
| P3 需求 | [#261 独立 AI 配置/消息删除](https://github.com/openilink/openilink-hub/issues/261) | 现有 per-Bot 模型名覆盖与 bot/sender 历史隔离可用；独立服务配置和删除历史能力尚缺，需单独界定凭据隔离、删除语义和界面。未静默添加或删除用户数据。 |
| P3 现有文档 | [#262 App 开发文档](https://github.com/openilink/openilink-hub/issues/262) | 仓库已有 docs/app-development.md，涵盖 HTTP/WebSocket、工具、作用域与安装 token。无需另建一套协议。 |
| P3 平台边界 | [#268 代个人微信好友聊天](https://github.com/openilink/openilink-hub/issues/268) | 项目当前接入 iLink/ClawBot；没有个人聊天监控接口。没有用 Hub 补丁声称获得该能力。 |
| P3 待场景 | [#239 转发微信消息](https://github.com/openilink/openilink-hub/issues/239) | 维护者询问具体消息类型与操作路径，尚无足够复现材料；当前 Hub 支持媒体不等于微信客户端允许所有消息直接转发。 |
| P3 平台/需求 | [#237 群聊](https://github.com/openilink/openilink-hub/issues/237) | 当前 provider 无通用群聊加入/个人好友消息读取能力；Hub 不能单方面解除上游平台限制。 |
| P3 需求 | [#236 Bot SDK](https://github.com/openilink/openilink-hub/issues/236) | 维护者已确认官方 SDK 是 enhancement；应独立设计版本和认证契约，不在缺陷补丁里临时拼一套。 |
| P3 外部 App/需求 | [#215 插件与定时任务](https://github.com/openilink/openilink-hub/issues/215) | 上游已移除旧无配额 cron，计划改第三方 App；本轮不恢复旧的共享调度器。图标需对应 App/registry 资源证据。 |
| P3 FAQ | [#188 常见问题](https://github.com/openilink/openilink-hub/issues/188) | 这是汇总文档，不是单一可关闭缺陷；文件上传500评论缺少可重放服务端证据。fork docs/windows.md 已补Windows运行/密钥/数据说明。 |

## 本轮验收约束

- 对新缺陷先保留失败测试证据，最小修复后运行相同测试。
- 真实账号、微信客户端显示和第三方 App 运维未参与测试；mock/SQL 通过不等于这些外部场景已被验证。
- Linux/PostgreSQL/S3 与 native Windows 必过检查、vet、race 均需通过才合并。
- 完整旧 root integration audit 的16个已知失败单独保留；不得通过删除旧测试制造全绿。
- 本机正在运行的615cfaa实例和用户数据库不受本轮源码修复影响。
