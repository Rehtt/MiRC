# MiRC：在 Mac 上用小米蓝牙语音遥控器（第一代）

把小米蓝牙语音遥控器第一代（小米盒子 4S 随附，VID `0x2717`，PID `0x32B8`）当作 Mac 的遥控器和麦克风用：

- 遥控器按键在 Mac 上发出按键，可自定义映射，支持组合键和长按连发。
- 语音键说话时，声音送入虚拟麦克风 BlackHole 2ch，任何软件都能选它录音。
- 语音键也可以设成语音输入，说的话直接转成文字，输入到当前光标处。说「嘿 Siri」开头会唤起 Siri。

Mac 无法直接和这台遥控器配对，所以由一台已 root 的 Android 手机连接遥控器，经 Wi-Fi 转发给 Mac。

```
遥控器 ──蓝牙──> Android 手机（MiRC Bridge） ──Wi-Fi TCP 47800──> Mac（MiRC Receiver）
```

## 准备

**Mac**
- Apple 芯片的 Mac。
- Homebrew：`brew install go ffmpeg blackhole-2ch`。

**Android 手机**
- 已用 Magisk root。开发时用的是小米 9，Android 9。
- 构建 APK 需要 Android SDK 的 build-tools 35.0.0 和 platform android-34，以及 JDK。

## 安装

### Mac 接收端

```sh
cd mac && ./build.sh
open "build/darwin-arm64/MiRC Receiver.app"
```

首次运行时，在「系统设置 › 隐私与安全性 › 辅助功能」里允许 MiRC Receiver，否则按键发不出去。程序只有菜单栏图标，没有 Dock 图标。

### Android 转发端

```sh
cd android && ./build.sh
```

转发端要以 priv-app 身份运行才能拿到 `BLUETOOTH_PRIVILEGED` 权限，所以通过 Magisk 模块安装：

1. 把 `android/magisk/` 作为模块 `mirc_bridge` 复制到手机：
   ```sh
   adb push android/magisk /data/local/tmp/mirc_bridge
   adb shell su -c 'cp -r /data/local/tmp/mirc_bridge /data/adb/modules/ && rm -rf /data/local/tmp/mirc_bridge'
   ```
   然后重启手机，让 Magisk 挂载模块。`build.sh` 每次都会把新 APK 复制进 `android/magisk/`。
2. 以后更新时，把新 APK 复制到 `/data/adb/modules/mirc_bridge/system/priv-app/MiRCBridge/`，再执行 `adb install -r MiRCBridge.apk`，不用重启。

#### 为什么需要 Magisk 模块

遥控器的按键、语音键状态和音频都走蓝牙 HID 服务（`0x1812`）。Android 不让普通应用读这个服务的通知，也不让它们往里写报告。没有 `BLUETOOTH_PRIVILEGED` 权限，就收不到音频和语音键状态，也发不出开麦命令，遥控器不会推送声音。

光有 root 也不够。这个权限的级别是 `signature|privileged`，`pm grant` 授不了。系统只在开机扫描应用时授予它，条件是同时满足两点：
- APK 在 `/system/priv-app/` 里。
- `/system/etc/permissions/` 里有白名单文件授权这个应用。

模块里正好放了这两样：`MiRCBridge.apk` 和 `privapp-permissions-mirc.xml`。

`/system` 默认只读，直接改要重新挂载，有些机型还得关掉 dm-verity。Magisk 在开机时把模块文件叠加到 `/system` 上，不动系统分区本身。想撤销，删掉 `/data/adb/modules/mirc_bridge` 再重启就行。

## 使用

1. 在手机的系统蓝牙设置里配对遥控器。MiRC Bridge 会在已配对设备里按名字找它（名字含「遥控器」「Xiaomi RC」或「Mi RC」）。
2. 打开 Mac 上的 MiRC Receiver。菜单栏图标里能看到本机地址，点令牌一项可复制令牌。
3. 打开手机上的 MiRC Bridge，填入 Mac 地址和令牌，点「保存并连接」。转发在前台服务里运行，熄屏后仍有效。手机重启后会自动开始转发。
4. 需要麦克风的软件里选「BlackHole 2ch」，按住语音键说话。

### 按键映射

菜单栏「按键映射…」（⌘,）可以给每个键选一个动作：
- 预设动作：方向键、Return、Esc、音量、播放暂停等。
- 「自定义按键」：可录 ⌘⌥⌃⇧ 组合键。单独录一个修饰键，就是「按住 ⌘」这类动作，按住期间其他键都带上这个修饰键。

保存后立即生效。

### 语音输入

在「按键映射…」里把语音键设成下面任一种。语音输入时，声音不会送进 BlackHole。

| 模式 | 说明 |
| --- | --- |
| 语音输入（系统识别，实时） | 用 macOS 自带的语音识别，边说边出字，不需要密钥。第一次使用时要允许「语音识别」权限。 |
| 语音输入（DeepSeek） | 松开语音键后，整段发给 DeepSeek 识别再输入。需要在设置里填 DeepSeek 密钥。 |

一句话以「嘿 Siri」开头时会唤起 Siri：
- 系统识别模式：这次按键剩下的声音改送进 BlackHole，Siri 从那里听你说。前提是系统默认输入设备设为 BlackHole 2ch。
- DeepSeek 模式：把「嘿 Siri」后面的话打进 Siri 的输入框，再按回车。

## 文件位置

| 内容 | 路径 |
| --- | --- |
| 令牌、按键映射、日志等级 | `~/.config/mirc/` |
| DeepSeek 密钥 | `~/.config/mirc/deepseek_key`（权限 0600） |
| Mac 端日志 | `~/Library/Logs/MiRC Receiver.log` |
| 手机端日志 | `adb logcat -s MiRC` |

日志默认是安静模式，只记错误。排查问题时在菜单栏「日志」里切到「详细」。日志不会记录令牌、密钥、音频和识别出的文字。

## 开发

```sh
cd mac
go test -race .      # 单元测试，不需要遥控器和权限
go run . -dry-keys   # 命令行调试，只记录按键，不实际发出
```

`go vet` 会对 `audio.go` 报 7 条 `possible misuse of unsafe.Pointer`。这些指针来自 FFmpeg 和 AudioQueue，不受 Go 的垃圾回收管理，属于预期警告。

## 注意

- 令牌和音频在局域网内明文传输，只在可信网络里使用。
- 同一时间只服务一台手机。

## 更多

[docs/research.md](docs/research.md) 记录了完整的研究过程，包括 Mac 直连失败的原因、协议细节、真机测试记录、参考项目和待办事项。

## 许可证

[MIT](LICENSE)。BlackHole（GPL-3.0）和 FFmpeg 由用户自行安装，不随本项目分发。

本项目与小米公司无关。
