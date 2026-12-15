# 音轨导出（fn-trackout）

在飞牛 fnOS NAS 本地批量把视频提取为音频的原生应用。全程本地处理，不联网、不查询云端曲库、不修改源文件。

- 应用名称：音轨导出
- 应用 ID：`trackout`
- 版本：以 GitHub Release 标签或 `package/manifest` 为准
- 最低 fnOS：`1.2.1202`
- 架构：`x86`（x86_64）与 `arm`（ARM64）双包
- 访问方式：fnOS 统一网关 `/app/trackout`

## 功能

- 导出 `MP3` / `M4A` / `FLAC` / `WAV`，支持码率、采样率、声道与输出预设。
- 目录递归扫描、原生文件选择与用户级目录授权。
- 多音轨选择；同名字幕或内嵌文本字幕生成 `.lrc` 歌词，图像字幕明确标记不支持。
- 输出名清洗、本地歌名标签、任务队列、实时进度、取消与重名避让。
- 内置与自定义预设、最近 200 条历史、结果下载/复制路径、并发数 1–8。
- 安装向导可配置默认输出目录、默认格式与并发数。
- 本机脚本 API：Unix Socket + 令牌鉴权，供脚本/智能体扫描、入队、查询与取消任务。

## 安装

### 应用中心手动安装（推荐）

1. 从 GitHub Release 下载对应架构的 FPK 及其 `.sha256` 校验文件。
2. 如需校验完整性，在文件所在目录执行 `sha256sum -c "trackout_${VERSION}_x86.fpk.sha256"`（`VERSION` 换成实际版本号）。
3. 打开 fnOS 应用中心，通过「手动安装」入口选择下载的 FPK 完成安装。若应用中心未显示该入口，请先在 NAS 上执行 `appcenter-cli manual-install enable`。
4. 安装向导会要求确认默认输出目录、默认格式和并发数；输出目录必须是已授权共享目录内的绝对路径。

ARM 设备下载 `trackout_${VERSION}_arm.fpk` 及其校验文件。安装后在 fnOS 桌面打开「音轨导出」即可，通过统一网关访问。HTTP（5666）与 HTTPS（5667）门户均可使用。

### 命令行安装（可选）

习惯命令行时，把 FPK 上传到 NAS 后执行：

```bash
VERSION="<发布版本号>"
sha256sum -c "trackout_${VERSION}_x86.fpk.sha256"
appcenter-cli install-fpk "trackout_${VERSION}_x86.fpk" -v 1
appcenter-cli start trackout
appcenter-cli status trackout
```

ARM 设备改用 `"trackout_${VERSION}_arm.fpk"` 及其校验文件。

## 使用流程

1. **授权目录**：在应用内选择视频文件，或在 fnOS 应用设置中授权共享目录。
2. **选择视频**：支持原生多选、目录浏览与目录批量扫描。
3. **设置转换**：选择输出目录、格式、预设、音轨、歌词、输出名过滤与并发数。
4. **开始转换**：在任务队列查看进度；已完成任务可下载音频/歌词或复制结果路径。

## 本地脚本 API

令牌与 socket 位于应用数据目录：

```bash
TOKEN="$(cat "$TRIM_PKGVAR/local_api_token")"
SOCKET="$TRIM_PKGVAR/local-api.sock"

curl --unix-socket "$SOCKET" -H "Authorization: Bearer $TOKEN" \
  http://localhost/local/v1/config

curl --unix-socket "$SOCKET" -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"items":[{"path":"<视频文件绝对路径>"}],"outputDir":"<已授权输出目录>","format":"mp3"}' \
  http://localhost/local/v1/tasks
```

本地 API 不开放 TCP 端口；身份固定为 `local-api`，与 NAS 用户 UI 数据隔离。详细端点见 `backend/internal/trackout/localapi.go`。

## 从源码构建

Ubuntu 22.04 / 24.04 的依赖安装、FFmpeg 资源准备与双架构 FPK 构建步骤见 `docs/开发环境搭建指南.md`。

## 许可证与声明

- 应用代码：MIT，见 `LICENSE`。
- 第三方组件：见 `THIRD_PARTY_NOTICES.md`。
- FFmpeg：固定版本 LGPL 静态构建，FPK 内附 `app/LICENSE.FFmpeg`。
