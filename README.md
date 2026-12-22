**English** · [Русский](docs/README.ru.md) · [简体中文](docs/README.zh-CN.md)

**PUKEY DG-LAB** is a fan mod for [Drunken Goddess Reflux](https://store.steampowered.com/app/4150720/?l=english). It links the game to a Coyote 3.0 through the DG-LAB app and adjusts intensity as your character gets more or less drunk.

**[Download the mod](https://github.com/ShikiDayo/pukey-dglab-mod/releases)**

<p align="center"><img src="docs/assets/pukey-dglab-banner.jpg" width="480" alt="The mod in a nutshell"></p>

> [!WARNING]
> **If you start a new save**, you may need to beat Femme in the first mandatory match, then return to the main menu and continue your game from there.

## What it does

- **Intoxication scale.** Intensity rises and falls with intoxication. Use the game’s maximum or set your own. For example, with a maximum of 20, seven points of intoxication give 35% of each channel’s limit.
- **Channels A and B.** Set independent limits within the caps set in DG-LAB. Set a channel’s limit to zero to disable it.
- **Loss.** Alternate between two intensity levels after every loss or only on Game Over. Choose the levels, interval and duration, then preview the effect without a phone.
- **V4 waiting.** If the game loses focus or game data is unavailable, the mod requests zero on both channels. Output can resume automatically if the session is still authorized. Interrupted loss patterns never replay.
- **HUD and controls.** Check intoxication, connection status and A/B levels without opening the menu. Adjust HUD position, size, opacity and hotkeys under **Interface**. Switch languages under **Advanced → Language**.

## Install

Choose one ZIP from the [Releases page](https://github.com/ShikiDayo/pukey-dglab-mod/releases):

- **UE4SS already installed** — download `…-mod-only.zip`.
- **No UE4SS installed** — download `…-win64.zip`. It includes UE4SS 4.0.0.

Before installing, close the game and bridge and back up your saves. Do not overwrite another loader.

### Windows x64

1. Open the game folder. In Steam, right-click the game and select **Manage → Browse local files**.
2. Extract the ZIP contents **into this folder**, not into `Win64`.
3. Launch the game and press **F9** to open the mod menu.

### Linux (Proton)

1. In Steam, right-click the game and select **Manage → Browse local files**.
2. Extract the ZIP contents **into the folder that opens**, not into `Win64`.
3. In Steam, open the game's **Properties → General → Launch Options**.
4. Paste this command:

   ```text
   WINEDLLOVERRIDES="dwmapi=n,b" %command%
   ```

   If you already use `WINEDLLOVERRIDES`, append `;dwmapi=n,b` inside the quotes. Keep only one `%command%`.
5. Launch the game and press **F9** to open the mod menu.

**When updating**, keep `ue4ss/Mods/PukeyDGLab/settings.ini` and replace the mod’s scripts, DLL and EXE together.

## Connect and control

To control a Coyote 3.0, install the DG-LAB app on your phone. Connect your phone and PC to the same trusted local network.

1. **F9** opens the menu. (To try the mod without output, you can leave the server closed and select **Loss → Simulate without output**. The menu does not pause the game, and closing it **does not stop** output.)
2. Connect the Coyote to the DG-LAB app. Set limits you're comfortable with in the app and under **Limits** in the mod. Both mod limits default to zero.
3. The mod currently controls **intensity only** and does not send custom waveforms. In the DG-LAB app, make sure **the intensity of both channels A and B is zero**. **Unmute** only the channels you plan to use and start your chosen pattern without raising the intensity.
4. In the mod, choose **Connection → Socket V4 → Open server** and scan the QR code in DG-LAB. Keep the code private and never expose the port to the internet.
5. Wait for zero confirmation with the game in focus. **Start** grants permission for the session, even in the main menu. **On** can mean waiting; **Sending** means commands are being sent, not that physical output was measured. Output can resume automatically when valid game data returns.
6. **F8** requests a stop and revokes permission when received. Check both channels in the app and **Close server** when done. If the status is unknown or a stop is pending, stop the device directly. F9 and F8 are the default keys.

Keep **Ignore open circuit** off except for bench tests with both leads disconnected. It sends real commands. Legacy V3 intensity does not expire automatically.

[Architecture, safety checks and build instructions](docs/architecture.md)

<details>
<summary><strong>See the mod — four menu tabs and the HUD</strong></summary>

These interface previews use sample data. Select an image to enlarge it.

<table>
  <tr>
    <td width="50%" align="center"><a href="docs/assets/ui/en-connection.png"><img src="docs/assets/ui/en-connection.png" width="320" alt="Connection with zero levels confirmed"></a><br><b>Connection</b></td>
    <td width="50%" align="center"><a href="docs/assets/ui/en-limits.png"><img src="docs/assets/ui/en-limits.png" width="320" alt="Channel limits with the scale maximum set to 20"></a><br><b>Limits</b></td>
  </tr>
  <tr>
    <td width="50%" align="center"><a href="docs/assets/ui/en-loss.png"><img src="docs/assets/ui/en-loss.png" width="320" alt="Loss preview alternating between two intensity levels"></a><br><b>Loss</b></td>
    <td width="50%" align="center"><a href="docs/assets/ui/en-interface.png"><img src="docs/assets/ui/en-interface.png" width="320" alt="HUD settings and hotkeys"></a><br><b>Interface</b></td>
  </tr>
  <tr>
    <td colspan="2" align="center"><a href="docs/assets/ui/en-hud.png"><img src="docs/assets/ui/en-hud.png" width="300" alt="Local HUD showing 5 of 17 intoxication points and calculated A/B levels"></a><br><b>HUD</b></td>
  </tr>
</table>

</details>

## Future ideas

- [ ] Custom waveform support.
- [ ] A variety of patterns for losses.
- [ ] Adjustable minimum intensity.
- [ ] Progressive scaling: intensity rises faster as intoxication increases.
- [ ] Adjustable intoxication threshold for starting output.
- [ ] Intensity based on Femme’s stats.
- [ ] Reactions to more in-game events.
- [ ] Compatibility with [PUKEY Online](https://github.com/iamshiro/pukey-online-mod).

---

> **PUKEY DG-LAB** is an unofficial fan-made mod for *Drunken Goddess Reflux*. It is not affiliated with or endorsed by the game’s developers, its publisher, or DG-LAB. All rights to the game and trademarks belong to their respective owners.
>
> This mod sends commands to a physical device. Follow the manufacturer’s instructions and keep the device within reach. If the connection drops, the F8 stop command may not reach the device.

**License & Assets.** The mod’s source code and documentation text are licensed under the [MIT License](LICENSE). The banner is excluded from that license. Its character artwork is based on original assets by the game’s developers and is used solely to present this fan mod for non-commercial purposes.
