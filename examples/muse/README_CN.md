# Muse 管理模块

在 v8 管理接口下增加账号概览、周用量、排队、冷却以及单账号管理操作。生成仍交给原有提供方。需配合管理面板的同名分支使用。

## 构建和安装

1. 保留上游仓库为 upstream，自有仓库为 origin。从两个项目的 `custom/muse` 分支分别构建。后端使用项目的 Dockerfile，面板使用 `bun install --frozen-lockfile` 和 `bun run verify`。
2. 把面板产物 `dist/index.html` 作为 `management.html` 放在仓库外的独立目录。只读挂载该目录到后端，把容器内的绝对路径设为 `CPA_MUSE_DIR`。管理接口沿用 CPA 自身的登录和权限。
3. 通过 `CPA_MUSE_MODE` 选择下表中的模式。只有设置了模式和目录才会启用。更新前记录两份代码的提交版本、当前服务镜像和挂载，备份原有部署配置。停用时移除模块环境变量与挂载，恢复原有镜像。不要在不同设备间复制账号或运行数据。

|模式|作用|
|---|---|
|snapshot|只读显示已过滤的 snapshot.json。拒绝修改操作。|
|restricted|通过专用的 SSH 连接管理账号。容器端使用 CPA_MUSE_ADDR 指定主机和端口，CPA_MUSE_USER 指定登录用户。|
|local|仅供本机受信任的原生进程使用，通过 CPA_MUSE_SSH_ALIAS 指定已信任的主机别名。|

## 受限模式

在号池机器上安装 `internal/api/muse_accounts.py`。只给此集成单独授权，限制来源地址，使用固定命令运行 Python 隔离模式，禁用交互式终端、转发和用户启动脚本。禁止复用拥有通用登录权限的身份。固定命令通过环境变量 `MUSE_POOL_DIR`、`MUSE_POOL_CONTAINER`、`MUSE_POOL_PORT` 选择该机器本地的服务目录、容器及回环端口。脚本从服务目录的 service.env 获取本机授权，只接受 list 及指定编号的 quota、pause、resume，拒绝其他命令。

在客户端独立目录中准备专用 identity 和经过独立确认的 host.pub。限制目录和文件权限，只读挂载，切勿提交到版本库。每台机器独立授权，可单独撤销。不要挂载整个用户目录。正式切换前应验证未登录访问被拒、列表正常、无效操作被拒、上游主机身份不匹配时连接失败。

登录入口需要客户端另行提供本地的临时授权窗口，未启动时不影响管理和视频生成。同步代码不会自动启动浏览器、部署服务或同步账号。运行 `python3 -I -B examples/muse/test_management.py` 可用模拟数据测试管理逻辑。
