# ADR-0013：使用 Mailpit 验收 SMTP 和浏览器邮件流程

- 日期：2026-11-30
- 状态：已采纳

## 背景

现有 Playwright 用例从 Go 测试进程读取邮件链接，可以验证账号操作。开发者手动验收时还需要观察实际投递的邮件、收件人和可打开的链接。使用线上 SMTP 会依赖服务商凭据和真实收件地址。

## 决定

本地 Compose 增加可选的 Mailpit，固定官方镜像版本，只向宿主机回环地址发布 SMTP 和收件箱端口。浏览器测试提供两种运行方式，复用相同的页面操作和隔离数据库。默认方式保留进程内收件箱；SMTP 方式使用项目现有的邮件发送器，由 Playwright 通过 Mailpit API 读取本轮邮件。CI 运行两种方式。

## 后果

本机可以验收邮件的生成、投递及后续页面操作。SMTP 方式需要运行 Mailpit 容器并占用两个本地端口；固定版本随项目依赖策略更新。公网域名、服务商认证和最终入箱仍需在部署环境验证。

相关决策见 [SMTP 与注册](0011-smtp-email-verification-and-registration.md) 和 [Vue 认证界面](0012-vue-authentication-interface.md)。镜像与版本见 [Mailpit Docker 文档](https://mailpit.axllent.org/docs/install/docker/) 和 [v1.34.0 发布记录](https://github.com/axllent/mailpit/releases/tag/v1.34.0)。
