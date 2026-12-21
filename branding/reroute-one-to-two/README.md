# reRoute — One to two

用户选定的 1 号圆润分流款：左侧一个入口，右侧两个出口。

- `mark.svg`：黑色纯矢量标志；`mark-orange.svg` / `mark-white.svg` 为固定色版本。
- `app-icon.svg`：橙色底、白色标志，附 16–1024 px PNG。主色为 `#EF6A44`。
- `menu-bar.png` / `menu-bar@2x.png`：22 / 44 px 黑色透明模板；白色版本用于深色预览。
- `logo-horizontal*.svg`：横向组合标志，文字已转路径，无字体依赖。
- `reRoute.icns` / `reRoute.iconset/`：macOS 图标交付。

`preview.png` / `preview.svg` 展示彩色、单色和实际像素尺寸。

图形使用闭合贝塞尔路径。`build-assets.py` 是导出脚本；修改轮廓后运行 `python3 branding/reroute-one-to-two/build-assets.py` 重新导出。文字轮廓来自 macOS 自带 Arial Bold，仅包含 reRoute 这个字标，不附带字体文件。
