---
name: rollmori-macos-interaction
description: 设计、实现或审查 RollMori 桌面端的 Mac 交互。用于照片网格、归档成果、工具栏、分段控件、键盘导航、预览、弹窗、焦点和可访问性。仅调整服务端或移动端时无需使用。
---

# RollMori 的 Mac 交互约定

从一个可复现的用户任务开始。按「进入位置 → 当前选择 → 可执行操作 → 返回位置」走一遍，记录鼠标和键盘各自的路径。先检查现有交互和快捷键，再确定本次需要改变的部分。

## 选择适合任务的控件

- 跨工作区切换沿用侧栏。在同一区域切换密切相关的视图时使用单选分段控件。始终显示当前项，再次点击保持选中。使用有名称的控件组，选择状态同时用文字或形状和程序可读状态表达。
- 把常用操作放在受影响的内容旁。单击选中后显示检查信息，提供可见的预览入口。保留列表位置，避免选中时把目标推到指针之外。
- 沿用项目语义色、全局字号、现有图标和窗口约束。优先保证文件名、状态和主要操作可见。路径可换行或复制。长文本、离线、空列表、读取中和失败均应可退出或重试。

## 让键盘和指针指向同一份内容

- 照片网格采用一个 Tab 入口，Shift+Tab 能离开。根据实际渲染列数处理方向键，覆盖首尾项、末行不满、窗口缩放和翻页。用稳定的副本标识定位选中项，同一资产在不同盘上可以有多份副本。
- 归档网格单击选择，双击、空格、Return 或可见按钮打开应用内快速预览。预览中左右切换，Esc 只关最上层，关闭后焦点回到刚看的项目。若项目已消失，返回仍可见的视图控件。输入法合成、文本编辑和有修饰键的系统命令保持原语义。
- 弹窗用有可访问名称的原生 dialog 和 showModal。检查 Tab 焦点范围、默认按钮和取消。检查 App.tsx 的捕获阶段、原生菜单事件和冒泡快捷键，避免一个按键触发两次或穿透底层。
- 只把缩略图称为预览。视频海报、离线占位和已核验原件要清楚区分。归档成果以本地归档记录定位副本。选择、翻页或预览不能触发云取回、解冻、归档写入或删除。释放需经过 Core 预览及独立确认。

## 验收并留下证据

1. 为本次行为添加回归断言，包含一次反向检查，例如取消后焦点、未触发的写请求或失败后的返回路径。归档交互执行 `make test-desktop` 后运行 `python3 -B tests/e2e_archive_tiers.py`。
2. 在隔离浏览器检查浅色、深色、放大字体、键盘和鼠标。核对中英文文案，检查可见焦点、遮挡与横向溢出。仅做 DOM 检查时说明尚未用 VoiceOver 人工验收。
3. 依据同级 `homeroll-verify/SKILL.md` 使用 DeskLoop 隐藏窗口，核对 880×620 与 1040×680。归档预览使用隔离合成样本及 `plan_quicklook`。检查焦点和可见性监测结果。交互优化不构成安装、重启或操作现场窗口的授权。

## 依据和适用范围

- Apple 官方 [Designing for macOS](https://developer.apple.com/design/human-interface-guidelines/designing-for-macos)、[Keyboards](https://developer.apple.com/design/human-interface-guidelines/keyboards)、[Segmented controls](https://developer.apple.com/design/human-interface-guidelines/segmented-controls)。
- 社区 [macos-design-guidelines 1.0.0](https://github.com/ehmo/platform-design-skills/blob/571fd52e2d9705253a73b8f919a424ff95ad5bbe/skills/macos/SKILL.md)（MIT），参考 3.3、5.2、5.3、5.6、5.7 和 11.5。采用其交互原则，结合 React、Tauri 和项目安全约定制定上述行为。应用内预览使用现有本地缩略图，不调用系统 Quick Look。
