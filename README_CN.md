# Muse 账号管理 · CPA 插件

登录 CPA 后点侧栏「Muse 账号」，或在同一地址打开 `/management.html#/plugin-pages/muse-pool/0`。旧的 `/v0/resource/plugins/muse-pool/open` 会跳到这个页面。已登录的面板代发当前插件的管理操作。退出 CPA、切换服务器或离开页面时关闭连接。首次登录、未恢复会话的新标签页和不同来源的地址仍需登录 CPA。只有添加或重登账号时才需要登录 Muse。优先使用本机回环地址，跨网络使用受保护的 HTTPS 或可信隧道。

## 更新后自动切换

首次从没有检测功能的旧面板迁移时，重新打开一次 CPA。此后，前台页面每分钟检查已部署的管理页，并在切回标签页、恢复联网时检查。服务器需要支持对管理页前 512 字节的 HTTP Range 请求。只有识别到不同的面板构建标记时才会重新下载页面，保留当前路由。登录后也会检查 CPA 和 Muse 插件版本，单独更新它们时重新加载管理区域。对话框、未保存的编辑和进行中的授权会推迟切换。该功能不会自动下载安装上游版本。

## 复用 CPA 登录

安装包中的 `panel/management.html` 与 v1.2.1 插件配套，基于 CPAMC v1.29.9。[面板源码](https://github.com/hongpeiqin/Cli-Proxy-API-Management-Center/tree/plugin/muse-session) 支持同源 Muse 会话和版本检测。登录信息由原 CPA 客户端处理。插件页只传递规定的七种操作和对应结果，无法通过此连接指定其他接口或请求头。旧的面板路由 #/muse 自动转到插件页。

在目标机把安装包里的 `panel` 放到稳定目录，按下方示例合并 Compose 挂载、环境设置和 CPA 配置。仅在需要保留定制面板时关闭面板自动覆盖。独立更新后端不影响只读面板，更新面板时应合并会话支持后单独测试和替换。插件仅复用配套面板的会话，已移除独立登录入口。

## 使用

- 点「添加账号」，在临时浏览器登录自己的专用账号，看到 Muse 聊天页后点「确认授权」。未完成时点「取消登录」。每个登录窗口最多运行 20 分钟。
- 在 Mac 上先点远程输入框，再按 `⌘V`。也可在登录窗口上方的粘贴框中使用系统粘贴菜单。只会在当前连接中转发你主动粘贴的纯文本，每次最多 4096 个字符。文本不会保留在粘贴框中，发送后请核对远程输入框。
- 查看当前可用账号、每周用量、额外余额、冷却状态、排队数、执行位，以及最近一次读取时间。「刷新列表」读缓存，「查额度」主动向上游查询。只统计有有效读数的账号，周剩余是平均值，不能用它推算固定视频数。
- 「暂停」「恢复」「重登」按编号操作。「移除」二次确认后撤销该号的本地授权。移除前会检查记录是否发生变化、是否正被使用。已生成的文件保留。
- 只在有号池的设备加载这个管理插件。调用端使用原来的 CPA 模型映射。停用本插件不会变更视频队列、并发、自动查额或调用渠道。若要停止分配任务，请在停用前暂停对应账号。

## 安装包和适用环境

`muse-pool-v1.2.1.so` 是 CPA 原生管理插件，采用 C ABI v1、注册协议 6，内嵌亮色管理页和 noVNC。已在 CPA v8.1.11、配套管理面板、Apple Silicon 的 Docker Desktop Linux ARM64 容器上验证。这个文件由容器加载，不能直接在 macOS 进程加载。插件不接管模型请求。

主机还需要可用的本机 Muse2API 号池、受限连接和临时登录镜像。只安装插件不会创建账号、迁移授权或安装模型服务。安装包不包含任何设备连接文件。以下命令在解压目录执行，示例中的目录和容器名应对应目标设备。

### 已有受限连接的号池主机

1. 备份 CPA 配置与 Compose 文件。确认没有在跑的任务后，停止目标 CPA 的整个 Compose 项目。安装工具默认服务名为 `cpa`，要求使用已有的 `plugins` 目录及只读连接目录。
2. 在 CPA 服务的 volumes 中保留下列挂载，按本机实际路径填写。不要覆盖已有的其他挂载。第二个目录只包含这个插件的三份连接文件。不要把通用 SSH 目录、号池数据或 Docker 套接字挂进 CPA。

```yaml
services:
  cpa:
    environment:
      MANAGEMENT_STATIC_PATH: /opt/muse-panel
    volumes:
      - ./plugins:/CLIProxyAPI/plugins
      - ${HOME}/.local/libexec/cpa-muse-pool/plugin:/opt/cpa-muse:ro
      - ./panel:/opt/muse-panel:ro
```

3. 检查插件目录中其他文件的来源。将以下字段合并到 CPA v8 配置，保留已有插件设置，避免重复顶层字段。已有的非默认插件路径请使用原路径并按实际目录手动放入 .so。

```yaml
management:
  disable-auto-update-panel: true
plugins:
  enabled: true
  dir: /CLIProxyAPI/plugins
  configs:
    muse-pool:
      enabled: true
      priority: 1
```

4. 在安装包目录执行以下命令，最后核对 CPA「插件 → 已安装」和左侧「Muse 账号」。安装工具会校验文件摘要、镜像架构、停服状态与挂载，只写入插件文件。部署前应另行确认安装包来源。

```sh
CPA_DIR="$HOME/cpa"
docker compose --project-directory "$CPA_DIR" stop
/usr/bin/python3 -I -B install.py install "$CPA_DIR"
docker compose --project-directory "$CPA_DIR" up -d --no-build --pull never
```

### 新号池主机首次准备

先部署本机的 Muse2API 并将管理接口限制在回环地址。此适配器面向 v1.6.20 的管理接口、`service.env` 和 `Muse-01` 至 `Muse-99` 专用编号。只读查询池状态应当正常。请先开启 Docker Desktop 和本机 SSH，使用当前普通用户执行下述准备步骤。插件仅连接容器所指的宿主机，连接方地址必须匹配本机回环限制。

已有 `local/muse-login:1` 可跳过第一行。新建镜像的 Dockerfile 是兼容环境示例，基础镜像与软件包改变后应重新验证登录画面。

```sh
docker build -f bridge/login/Dockerfile.login -t local/muse-login:1 bridge/login
/usr/bin/python3 -I -B install.py prepare --service-dir "$HOME/.config/muse2api" --container muse2api --port 18610
```

准备程序在 `~/.local/libexec/cpa-muse-pool` 生成本机专用连接，拒绝覆盖已有目录。仅在这台号池主机核对并追加生成的限定授权行，保留其中来源、转发和固定命令限制。不需要授予容器交互式终端权限。以下操作不会覆盖其他授权。

```sh
umask 077
mkdir -p "$HOME/.ssh"
rule="$HOME/.local/libexec/cpa-muse-pool/local-only.pub"
file="$HOME/.ssh/authorized_keys"
touch "$file"
chmod 600 "$file"
grep -Fqx -f "$rule" "$file" || { printf '\n' >> "$file" && cat "$rule" >> "$file"; }
```

按前一节挂载和安装。先验证账号读取，再用空编号打开并取消一次登录，不需要提交视频。连接程序通过本机 Unix 套接字按需运行，登录窗口单独回收。若设备的 Docker 网络不以回环地址访问宿主机，先确认连接路径，保持本机访问限制。

## 停用、卸载和回滚

- 临时关闭管理页，在 CPA 的「插件 → 已安装」中停用 `muse-pool`，保留其他插件和模型渠道。
- 卸载时先停止目标 CPA 项目。在原安装包目录执行 `/usr/bin/python3 -I -B install.py remove "$CPA_DIR"`。只会移除与包内文件完全相同的版本。若同时回退面板，恢复原面板路径和自动更新设置。移除对应配置和只读挂载，恢复之前的全局开关，重新启动并检查原有渠道。
- 永久撤销连接时，从本机授权文件中仅移除这台机器生成的那一条限定规则。卸载不清空号池。需要回滚时先停服，恢复升级前的插件文件和对应配置，保留最新账号和任务数据。
- 升级 CPA 时先用隔离实例验证插件协议、菜单、未授权请求、列表、登录画面和禁用测试。插件与生成服务的更新相互独立。已有自动查额和浏览器回收由生成端提供，`bridge/prepare_runtime.py` 与 `bridge/cpa_quota.py` 是可选的特定版本适配代码，安装程序不会改写上游服务。

## 从源码构建

```sh
go mod vendor
go test -race ./...
node --test checks/test_session.mjs
/usr/bin/python3 -I -B -m unittest discover -s checks
docker build --platform linux/arm64 --output type=local,dest=dist .
```

配套面板需要在对应的面板分支运行 `bun install --frozen-lockfile` 和 `bun run verify`，将 `dist/index.html` 另存为 `panel/management.html`。

原生入口由 CLIProxyAPI 的管理插件示例改写。第三方许可见 LICENSE 系列文件和 `web/novnc/LICENSE.debian`。noVNC 的可读源码随包提供。
