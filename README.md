<!-- TOC -->
* [VRCDancePreloader](#vrcdancepreloader)
  * [原理](#原理)
  * [使用方法](#使用方法)
    * [安装证书（可选）](#安装证书可选)
    * [设置代理](#设置代理)
  * [个性化](#个性化)
    * [配置文件](#配置文件)
    * [程序参数](#程序参数)
    * [设置代理规则](#设置代理规则)
    * [Clash Verge Rev (1.7及以上)](#clash-verge-rev-17及以上)
    * [Hosts 模式（无需 Clash 规则）](#hosts-模式无需-clash-规则)
    * [使用UU加速器](#使用uu加速器)
  * [VRChat ToS](#vrchat-tos)
  * [TODO](#todo)
<!-- TOC -->

# VRCDancePreloader

## 原理

通过监听PyPyDance在VRChat日志中打印的曲目队列提前下载即将播放的歌曲，从而在降低下载延迟的同时，不占用太多磁盘缓存。

## 使用方法

### 安装证书（可选）

程序使用goproxy代理视频的下载，如果需要支持处理https请求，需要安装根证书，程序首次运行后，会在自身目录下输出根证书`ca.crt`。
双击打开证书，点击“安装证书…”-“下一步”-“将所有证书都放入下列存储”-“浏览…”-“受信任的根证书颁发机构”。

### 设置代理

需要使用系统代理或者网卡代理来拦截VRChat的网络请求，考虑到用户代理的复杂性，本程序不会主动设置系统代理，建议使用Clash Verge
Rev或者Proxifier管理流量。详见“设置代理规则”。

## 个性化

### 配置文件

程序首次运行后，会在自身目录下输出一个配置文件`config.yaml`，是一些比较长、变化少的配置。

**当程序以GUI模式运行时，可以在设置界面中修改这些配置，修改后会自动保存到配置文件。**

```yaml
hijack:
  # 将软件设置为系统代理或者正确配置在其他代理工具中之后，本工具会拦截特定站点的视频请求
  # 作为代理服务器时使用的端口
  proxy-port: 7653
  # 本软件的拦截规则，设定哪些网站会被拦截
  intercepted-sites:
    - jd.pypy.moe
    - api.udon.dance
    - api.wannadance.online
    - api.dudufit.dance
  # 是否启用HTTPS劫持，如果启用，需要将软件目录下的证书配置为“受信任的根证书颁发机构”
  enable-https: true
# 本程序无视系统代理和环境变量，
# 需要通过以下配置程序自身下载视频、获取视频信息时使用的http代理，如果留空就不使用代理
proxy:
  # 访问PyPyDance获取视频和缩略图的代理，考虑到PyPyDance在内地有直连中华电信的线路，所以一般不需要配置代理
  pypydance-api: ""
  # 访问WannaDance API获取视频和缩略图的代理，一般不需要配置代理
  wannadance-api: ""
  # 下载YouTube视频使用的代理，目前还没做，不用设置
  youtube-video: ""
  # 请求YouTube API获取YouTube视频信息（如标题）的代理，如果你没有YouTube API key，就不用设置
  youtube-api: ""
  # 请求i.ytimg.com获取YouTube视频缩略图的代理
  youtube-image: ""
keys:
  # YouTube API key，配置后程序可以补全跳舞房日志中空缺的YouTube视频标题
  youtube-api: ""
youtube:
  # 允许通过YouTube API补全YouTube视频信息
  enable-youtube-api: false
  # 允许通过i.ytimg.com加载YouTube视频缩略图
  enable-youtube-thumbnail: false
  # 允许预加载YouTube视频，但是还没做
  enable-youtube-video: false
preload:
  # 提前加载的数量，比如设置为4，加载器会下载当前播放歌曲和后面4首歌
  max-preload-count: 4
download:
  # 最大同时下载的视频数量，优先下载靠前的歌曲，其余歌曲会排队等待
  max-parallel-download-count: 2
cache:
  # 配置磁盘缓存文件夹
  path: "./cache"
  # 配置预加载器缓存可以使用的最大磁盘空间，预加载器退出时会清空较早的视频直到腾出足够的空间
  max-cache-size: 300
  # 清空视频时，是否保留在收藏夹中的视频
  keep-favorites: false
  # 缓存文件的格式
  file-format: 1
db:
  # 本地数据库（用于存储播放历史和乐曲偏好）的路径，启动时会自动创建
  path: ./data.db
live:
  # 是否启用H5网页渲染的直播套件
  enabled: false
  # 网页渲染的直播套件的地址，默认为127.0.0.1:7652
  port: 7652
  # 网页渲染的直播套件的设置，JSON格式，请在浏览器中打开直播套件来设置
  settings: '{}'
```

### 程序参数

|            参数名称            | 含义                         |
|:--------------------------:|----------------------------|
|    `--vrchat-dir`或`-d`     | VRChat程序数据目录，用于搜索日志，一般无需设置 |
|        `--gui`或`-g`        | 是否显示GUI窗口，可以展示视频预加载状态      |
|        `--tui`或`-t`        | 是否在控制台显示TUI，以文字方式展示视频预加载状态 |
|    `--skip-client-test`    | 是否跳过启动时网络请求检查，加快启动速度       |
| `--disable-async-download` | 禁用边下边播，播放出现问题时可以试试禁用       |

## 设置代理规则

### Clash Verge Rev (1.7及以上)

进入“订阅”，右键点击当前使用的订阅，点击“编辑节点”，点击右上角的“高级”，在配置文件中输入：

```yaml
prepend:
  - name: 'vrcDancePreload'
    type: 'http'
    server: '127.0.0.1'
    port: 7653
append: [ ]
delete: [ ]
```

这样你就添加了一个名为`vrcDancePreload`的节点，如果你在程序参数里制定了端口，记得在里面改一下。

保存后，还是右键，点击“编辑规则”，点击右上角的“高级”，在配置文件中输入：

```yaml
prepend:
  - 'AND,((DOMAIN-SUFFIX,pypy.dance),(PROCESS-NAME-REGEX,VRChat)),vrcDancePreload'
  - 'AND,((DOMAIN-SUFFIX,pypy.dance),(PROCESS-NAME-REGEX,yt-dlp)),vrcDancePreload'
  - 'AND,((DOMAIN,api.udon.dance),(PROCESS-NAME-REGEX,VRChat)),vrcDancePreload'
  - 'AND,((DOMAIN,api.udon.dance),(PROCESS-NAME-REGEX,yt-dlp)),vrcDancePreload'
append: [ ]
delete: [ ]
```

这样你就添加了拦截VRChat和yt-dlp对api.pypy.dance(PyPyDance)和api.udon.dance(WannaDance)域名的所有请求的规则，并交给`vrcDancePreload`节点处理。

记得开Clash Verge的系统代理！

### Hosts 模式（无需 Clash 规则）

如果不想配置 Clash 的进程规则，可以让程序以 hosts 模式运行：程序监听本机 `127.0.0.1` 的 80/443 端口，由**单独的脚本**负责修改和还原 hosts 文件，程序启动、退出都不会改动 hosts。

1. 在 `config.yaml` 中把 `hijack.hosts-mode` 设为 `true`（或启动时加 `--hosts-mode` 参数），并确保 `hijack.intercepted-sites` 包含需要接管的站点（默认已包含 `api.pypy.dance`、`api.udon.dance` 等）。
2. 以管理员身份运行脚本，把 `intercepted-sites` 中的站点写入 hosts 并指向 `127.0.0.1`：
   ```powershell
   powershell -ExecutionPolicy Bypass -File scripts\hosts-mode.ps1 -Action apply
   ```
   也可以直接运行 `scripts\hosts-mode.cmd apply`（不带参数时为 `status`）。脚本会读取程序目录（或当前目录）下的 `config.yaml` 中的 `intercepted-sites`，可用 `-ConfigPath`、`-Hosts` 手动指定；脚本会自行请求管理员权限。写入的内容带有起止标记，重复执行不会累积重复条目；已有解析这些域名的 hosts 行会被注释并在还原时恢复。
3. 程序会在自身目录生成根证书 `ca.crt`，将其安装到“受信任的根证书颁发机构”，否则需要 HTTPS 劫持的站点（如 DuDuFitDance）会因证书不受信任而失败：
   ```powershell
   certutil -user -addstore Root ca.crt
   ```
4. 启动 VRCDancePreloader。程序启动后会监听 `127.0.0.1:80` 和 `127.0.0.1:443`；若端口被占用会在设置页/日志中报错。
5. 需要撤销时运行：
   ```powershell
   powershell -ExecutionPolicy Bypass -File scripts\hosts-mode.ps1 -Action restore
   ```

注意：

- hosts 修改是全局的，会影响机器上所有访问这些域名的程序，不只是 VRChat/yt-dlp；没有命中视频请求的流量仍会由程序透明转发到真实服务器。
- hosts 模式下不要再同时开启 Clash 的系统代理/TUN 或把上述域名交给 Clash 规则，否则流量不会到达本程序监听的本机端口；两者的接管方式二选一。
- 程序自身访问这些域名的请求会绕过 hosts 解析真实地址；如果配置了代理，会把真实 IP 交给代理并保留原始域名（Host/SNI），因此流量仍走代理加速，也不会因 Clash 等代理的 `use-hosts` 形成回环。
- 不要与 VRChat-DanceAssistant 等同样修改 hosts 的工具同时使用。
- 脚本不会接管 Bilibili 相关域名（`bilibili.com`、`b23.tv`、`xin.moe`、`hdslb.com` 等），即使旧配置里仍列有这些站点也会被忽略。
- 程序退出后 hosts 条目仍然保留（由脚本单独管理）；如果之后不再运行本程序，请执行 `restore`，否则这些域名的访问会失败。
- 关闭 `enable-https` 时，443 端口上的请求只做原始 TCP 转发，不进行 HTTPS 劫持。

### 使用UU加速器

由于UU加速器不提供规则转发，自身也不能配合Clash使用，因此提供一个有可能可行的方案：

使用路由模式的线路，然后在“网络和Internet”-“代理”-“使用代理服务器”中设置代理IP为`127.0.0.1`，端口为`7653`。

此时UU加速器会按自身规则拦截部分VRChat的请求，其余请求会走VRCDancePreloader，加载器只会处理和跳舞房相关的请求

## VRChat ToS

本项目仅对VRChat的日志进行监听，并利用代理对跳舞房的视频域名提供本地缓存，不会对房间数据进行修改，不以任何方式对游戏进行修改。本项目不是模组或者修改器，不违反VRChat的服务条款。

## TODO (近期)

- [ ] 稳定性优化，减少死锁
- [ ] 支持更多舞蹈房
- [ ] YouTube视频预加载（需要和yt-dlp完美配合，还没想好怎么做）
- [ ] <del>整合一下VRCX的API，实现PyPyDance的收藏同步</del>
- [ ] 完善H5直播功能
- [ ] 完善针对服务器限流和慢速下载时的降级策略

## TODO (计划加入v3)

- [ ] 自由控制各类来源歌曲是否预加载
- [ ] 新手指引/特性变更提示
- [ ] 展示更多的内部状态（下载队列、冷却时间）
- [ ] 添加心率传感器
- [ ] 重新设计软件界面，以更大的窗口同时展示更多信息，同时支持缩小为简略视图以便在Overlay插件上观看
- [ ] 通过[OpenVROverlayPipe](https://github.com/BOLL7708/OpenVROverlayPipe)实现SteamVR内通知
