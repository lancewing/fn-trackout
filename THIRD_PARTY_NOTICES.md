# 第三方声明

音轨导出（fn-trackout）以 MIT 许可证发布，应用自身代码见仓库根目录 `LICENSE`。以下第三方组件随源码仓库或 FPK 产物分发。

## FFmpeg（LGPL）

- 组件：`ffmpeg`、`ffprobe`，固定版本 `n9.1`，BtbN/FFmpeg-Builds 的 Linux 静态 LGPL 构建。
- 用途：探测媒体信息、提取并编码音频、读取文本字幕生成 `.lrc`。
- 许可证：LGPL 2.1 或更高版本；随包附带上游 `LICENSE.txt`，在 FPK 中为 `app/LICENSE.FFmpeg`。
- 上游发布页：<https://github.com/BtbN/FFmpeg-Builds/releases>
- 许可证说明：<https://www.ffmpeg.org/legal.html>
- 源码获取：对应固定 tag 的上游源码与构建材料可从上述发布页取得；本项目只分发未修改的上游静态二进制，不启用 GPL 或 nonfree 组件。

## @trimjs/web-app（MIT）

- 组件：`@trimjs/web-app` 0.7.x，打包进前端产物。
- 用途：调用 fnOS 原生文件选择器和用户目录授权。
- 许可证：MIT。
- 项目页：<https://www.npmjs.com/package/@trimjs/web-app>

## React / React DOM（MIT）

- 组件：`react`、`react-dom` 19.x，打包进前端产物。
- 许可证：MIT。
- 项目页：<https://react.dev/>

## Vite / @vitejs/plugin-react（MIT）

- 组件：`vite` 7.x、`@vitejs/plugin-react` 4.x，仅用于构建，不作为运行时服务分发。
- 许可证：MIT。
- 项目页：<https://vite.dev/>

## Go 标准库

- 后端仅使用 Go 标准库，没有额外 Go 模块依赖。
- Go 标准库采用 BSD 风格的 Go 许可证：<https://go.dev/LICENSE>

如发现声明遗漏，请提交 issue 或 PR 补充，我们会保持发布包与源码仓库中的声明一致。
