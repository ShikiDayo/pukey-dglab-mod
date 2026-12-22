[English](../README.md) · [Русский](README.ru.md) · **简体中文**

**PUKEY DG-LAB** 是[《酒鬼女神的酒诡》](https://store.steampowered.com/app/4150720/?l=schinese)的同人模组。它通过 DG-LAB 应用将游戏与郊狼 3.0 联动，根据角色的醉意自动调节输出强度。

<p align="center"><img src="assets/pukey-dglab-banner.jpg" width="480" alt="一图看懂"></p>

> [!WARNING]
> **如果使用新存档开始游戏**，你可能需要先在首场强制对局中击败梵·醺儿，然后返回主菜单，从那里继续游戏。

## 功能

- **醉意刻度。** 强度随醉意升降。可使用游戏内的最大值，也可自定义。例如，最大值设为 20 时，7 点醉意对应各通道上限的 35%。
- **A、B 通道。** 两个通道可分别设置上限，且不会超过 DG-LAB 应用中的限制。将某个通道的上限设为零即可关闭该通道。
- **失败。** 可在每次失败或仅在 Game Over 时交替使用两档强度。两档强度、切换间隔和持续时间均可调整，无需手机即可模拟效果。
- **V4 等待机制。** 游戏窗口失去焦点或游戏数据不可用时，模组会请求两个通道归零。若本次会话的授权仍然有效，输出可能自动恢复。已中断的失败模式不会重播。
- **小窗与操作。** 无需打开菜单即可查看醉意、连接状态和 A、B 通道强度。在**界面**页可调整小窗的位置、大小、背景不透明度和快捷键。在**高级 → 界面语言**中可切换语言。

## 安装

需要 Steam 版游戏，支持 Windows x64 和使用 Steam Proton 的 Linux。要控制实体设备，还需要一台郊狼 3.0 和装有 DG-LAB 应用的手机。手机和电脑须连接到同一可信局域网。

1. 关闭游戏和桥接程序，备份存档。在 Steam 中选择**管理 → 浏览本地文件**，确认该目录下有 `PUKEY_GODDESS_SHOT_TRICK/Binaries/Win64/`。
2. 只选**一个**压缩包，解压到 **Steam 打开的游戏根目录**，而不是 `Win64`。如果 `Win64` 中既没有 `dwmapi.dll` 也没有 `ue4ss/`，请用 `…-win64.zip`；如果已安装 UE4SS 4.0.0，请用 `…-mod-only.zip`。不要覆盖其他加载器。更新时保留 `ue4ss/Mods/RefluxDGLab/settings.ini`，同时替换模组的脚本、DLL 和 EXE。
3. 使用 Proton 时，在 Steam 启动选项中填写 `WINEDLLOVERRIDES="dwmapi=n,b" %command%`。如已有 DLL 覆盖设置，请合并并只保留一个 `%command%`。Windows 用户可照常启动游戏。

## 连接与操作

1. 按 **F9** 打开菜单。先保持服务器关闭，试用**失败 → 模拟运行（无输出）**。打开菜单不会暂停游戏，关闭菜单也**不会停止输出**。
2. 在 DG-LAB 应用中连接郊狼。在应用和模组的**限制**页中设置较低的上限。模组的两个通道上限默认为零。
3. 模组目前**只能调节强度**，暂不发送自定义波形。请在手机上的 DG-LAB 应用中选择并播放任意波形，**将 A、B 两个通道的强度都保持在零**。
4. 在模组中选择**连接 → Socket V4 → 开启服务器**，在 DG-LAB 中扫描二维码。不要分享二维码，也不要将端口暴露到公网。
5. 保持游戏窗口在前台，等待确认归零。即使在主菜单中，也可以按**启动**来授权本次会话。**已开启**可能表示正在等待；**发送中**只表示正在发送指令，并非实测输出。恢复有效的游戏数据后，输出可能自动恢复。
6. 按 **F8** 请求停止。桥接程序收到指令后会撤销授权。请在应用中检查两个通道，使用完毕后点击**关闭服务器**。若状态未知或尚未确认停止，请直接在设备上停止输出。F9 和 F8 为默认按键。

只有在两个通道的导线都已拔下时，才可开启**忽略开路**进行测试。此时发送的仍是真实指令。旧版 V3 的强度不会自动超时归零。

[架构、安全检查和构建说明（英文）](architecture.md)

<details>
<summary><strong>界面预览：四个菜单页和游戏小窗</strong></summary>

以下为使用示例数据渲染的界面，点击图片可放大查看。

<table>
  <tr>
    <td width="50%" align="center"><a href="assets/ui/zh-connection.png"><img src="assets/ui/zh-connection.png" width="320" alt="连接页显示已确认归零"></a><br><b>连接</b></td>
    <td width="50%" align="center"><a href="assets/ui/zh-limits.png"><img src="assets/ui/zh-limits.png" width="320" alt="醉意最大值设为 20 时的 A、B 通道上限"></a><br><b>限制</b></td>
  </tr>
  <tr>
    <td width="50%" align="center"><a href="assets/ui/zh-loss.png"><img src="assets/ui/zh-loss.png" width="320" alt="失败后交替使用两档强度的模拟效果"></a><br><b>失败</b></td>
    <td width="50%" align="center"><a href="assets/ui/zh-interface.png"><img src="assets/ui/zh-interface.png" width="320" alt="小窗和快捷键设置"></a><br><b>界面</b></td>
  </tr>
  <tr>
    <td colspan="2" align="center"><a href="assets/ui/zh-hud.png"><img src="assets/ui/zh-hud.png" width="300" alt="本地模式下的小窗显示醉意 5/17 和 A、B 通道的计算值"></a><br><b>小窗</b></td>
  </tr>
</table>

</details>

## 未来设想

- [ ] 支持自定义波形。
- [ ] 提供多种失败时触发的强度变化模式。
- [ ] 可设置最低输出强度。
- [ ] 支持非线性调节：醉意越高，输出强度增长越快。
- [ ] 可设置开始输出的醉意阈值。
- [ ] 根据梵·醺儿的游戏数据计算输出强度。
- [ ] 响应更多游戏事件。
- [ ] 兼容 [PUKEY Online](https://github.com/iamshiro/pukey-online-mod)。

---

> **PUKEY DG-LAB** 是《酒鬼女神的酒诡》的非官方同人模组，与游戏开发商、发行商及 DG-LAB 均无隶属关系，也未获得上述各方的官方认可。游戏及相关商标的权利归各自的权利人所有。
>
> 本模组会向实体设备发送指令。请遵循厂商的使用说明，并将设备放在触手可及的位置。连接中断时，按下 F8 发出的停止指令可能无法送达设备。

**许可证与美术素材。** 本模组的源代码和文档文字采用 [MIT 许可证](../LICENSE)。该许可证不适用于横幅图片。横幅中的角色插画基于游戏开发者的原创素材制作，仅用于本同人模组的非商业展示。
