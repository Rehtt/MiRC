# MiRC：在 Mac 上用小米蓝牙语音遥控器（第一代）

用小米蓝牙语音遥控器第一代（小米盒子 4S 随附，VID `0x2717`，PID `0x32B8`）控制 Mac，按住语音键说话，松开静音。Mac 无法直接和这台遥控器配对，需要一块 ESP32 或一台已 root 的 Android 手机。

## 选择方案

**首选原版 ESP32 经典蓝牙方案（MiRC HFP）。** 如果准备买开发板，选支持经典蓝牙和低功耗蓝牙（BLE）的 ESP32-WROOM-32（4 MB Flash）。Mac 配对后可以直接使用键盘、音量键和蓝牙麦克风，无需手机、Wi-Fi 或接收端。用 [MiRC Receiver](#mac-接收端) 可以把自定义键位[写入开发板](#把键位写入-esp32)，退出接收端后仍然有效。语音转文字需要接收端保持运行。

三种方案都通过 BLE 连接遥控器，区别在于如何把按键和声音送到 Mac。

| 对比项 | [原版 ESP32 经典蓝牙](#原版-esp32-独立固件)（首选） | [ESP32-S3 / C3 蓝牙转发](#esp32-蓝牙中继) | [安卓应用转发](#android-转发端) |
| --- | --- | --- | --- |
| 固件或应用 | MiRC HFP | MiRC Relay | MiRC Bridge |
| 连接 Mac | 经典蓝牙 | BLE | Wi-Fi 局域网（TCP） |
| 不运行 Mac 接收端 | 板载键位、媒体键、原生麦克风 | 板载键位、媒体键 | 无法转发到 Mac |
| 运行 Mac 接收端 | 自定义映射、语音输入，仍可使用原生麦克风 | 自定义映射、语音输入 | 自定义映射、语音输入 |
| 遥控器电量 | 系统蓝牙菜单按 10 档显示，接收端显示原始百分比 | BLE 电池服务和接收端提供原始百分比 | 暂不支持 |
| 录音软件选择的输入 | MiRC HFP，接管后也可选 BlackHole 2ch | BlackHole 2ch | BlackHole 2ch |
| 验证与限制 | 已实测按键、收音和系统识别，原生麦克风偶有短暂断音 | S3 已实测按键、收音和系统识别，C3 仅通过编译 | 小米 9 已实测按键和收音，需 Magisk root 和可信局域网 |

**什么时候选另外两种方案？**

- **已有 S3 / C3，或更看重连续录音**　选 MiRC Relay。两款芯片都不支持经典蓝牙，无法直接提供 HFP 麦克风。优先选已实测的 S3，使用 BlackHole 2ch 录音和唤醒 Siri 均已验证。
- **已有 root 的安卓手机，不想另买开发板**　选 MiRC Bridge。手机需要持续运行转发服务，Mac 需要运行接收端。令牌和音频在局域网内明文传输，请只在可信网络使用。

## 准备

- **两种 ESP32 方案**都用 ESP-IDF 构建和烧录。实测版本为 v6.1-dev（`cb4a55ace2`）。先激活 ESP-IDF 环境。
- **MiRC Receiver** 适用于 Apple 芯片的 Mac。构建需要 Xcode 命令行工具，用 Homebrew 安装依赖 `brew install go ffmpeg`。仅使用 MiRC HFP 的默认键盘和原生麦克风时可以跳过这一步。
- **Android 转发端**需要 Magisk root、Android SDK build-tools 35.0.0、platform android-34 和 JDK。实测手机为小米 9，运行 Android 9。

## 安装

### 原版 ESP32 独立固件

原版 ESP32 通过经典蓝牙连接 Mac，使用 [`esp32/hfp/`](esp32/hfp/) 下的 MiRC HFP 固件。已在 ESP32-WROOM-32（4 MB Flash）上验证。S3、C3 请使用 [MiRC Relay](#esp32-蓝牙中继)。

从仓库根目录执行以下命令，把串口替换为开发板的实际端口。首次烧录会更换分区表，在 4 MB 闪存后半区写入应用和配对数据。已有数据请先备份。

```sh
cd esp32/hfp
idf.py set-target esp32 build
idf.py -p /dev/cu.usbserial-0001 -b 115200 flash monitor
```

1. **配对遥控器**　关闭原配对手机的蓝牙，断开其他中继的电源。按住遥控器「主页＋菜单」约 3 秒，等串口显示 `remote: ready`。
2. **连接 Mac**　在「系统设置 › 蓝牙」里连接「MiRC HFP」。之前配对过测试固件的 Mac 可能仍显示「MiRC HFP Test」，可直接沿用已有配对。重启后开发板会尝试自动连回两端。
3. **使用按键**　方向键、确定（Return）、返回（Esc）、主页（Home）和音量键直接生效，支持长按连发。菜单和电源默认不映射。
4. **使用麦克风**　在录音或通话软件里选择「MiRC HFP」作为输入，打开收音后按住语音键说话。麦克风使用 16 kHz 单声道 mSBC。Mac 可能自动选择同名输出，开发板不播放声音，请将输出切回扬声器或耳机。
5. **可选的自定义映射和语音输入**　将固件和[接收端](#mac-接收端)都更新至 0.4.0，勾选「接管 MiRC HFP 按键和语音」。显示「已连接 MiRC HFP」后，在「按键映射…」中设置各键。将语音键设为「语音输入（系统识别，实时）」，按住说话，松开结束。使用拼音时请先完成组字。接管期间原生麦克风仍可用，取消勾选或退出接收端即可使用板上保存的键位（未写入时使用默认键位）。

已使用这套分区表的开发板，更新应用可在 `esp32/hfp/` 运行 `idf.py -p /dev/cu.usbserial-0001 -b 115200 app-flash`，保留配对数据。切换至其他中继时，遥控器需要重新配对。详见[协议和真机测试记录](docs/esp32-relay.md#原版-esp32-独立方案)。

### Mac 接收端

使用 DMG 时，先退出旧版，安装运行依赖 `brew install ffmpeg`，再把 MiRC Receiver 拖入「应用程序」。本地构建的安装包未经过 Apple 公证。

从 0.4.1 起，**BlackHole 是可选依赖**。按键映射、写入 ESP32、查看电量、系统识别和 DeepSeek 语音输入都可以单独使用。原版 ESP32 的原生麦克风直接在录音软件中选择「MiRC HFP」即可。

仅在需要把遥控器声音转给其他应用作为虚拟麦克风时，运行 `brew install blackhole-2ch` 并重启接收端。菜单显示「音频转发至 BlackHole 2ch」后，在录音软件中选择同名输入设备。找不到或无法打开设备时，菜单显示「音频转发未启用」，接收端不会改用扬声器播放。

从源码构建时，在仓库根目录执行以下命令。

```sh
cd mac && ./build.sh
open "build/darwin-arm64/MiRC Receiver.app"
```

首次运行时，在「系统设置 › 隐私与安全性 › 辅助功能」里允许 MiRC Receiver，否则按键发不出去。程序只有菜单栏图标，没有 Dock 图标。原版 ESP32 的「接管 MiRC HFP 按键和语音」与 S3、C3 的「启用 MiRC Relay 蓝牙中继」互斥。仅使用原版 ESP32 且不希望监听 TCP 时，退出接收端后从 `mac/` 运行 `open "build/darwin-arm64/MiRC Receiver.app" --args -hfp-only`。

**查看遥控器电量**　将开发板固件和接收端都升级至 0.4.0 或更高版本。接管后，打开 MiRC Receiver 菜单，在连接状态下方查看遥控器上报的电池百分比。遥控器断开或尚未读到有效值时，菜单显示「遥控器电量未知」。重新连接后自动刷新。

不运行接收端时，原版 ESP32 仍通过 HFP 上报电量，S3 / C3 则通过 BLE 电池服务上报。系统蓝牙菜单可能取整或保留上一次的读数，查看原始百分比请以接收端为准。

### ESP32 蓝牙中继

激活 ESP-IDF 环境，从仓库根目录执行 `cd esp32`，按开发板型号构建固件。

| 开发板 | 首次构建 |
| --- | --- |
| ESP32-C3 | `idf.py set-target esp32c3 build` |
| ESP32-S3（默认） | `idf.py build` |

以后运行 `idf.py build` 即可。更换芯片时先运行 `idf.py set-target esp32c3` 或 `idf.py set-target esp32s3`。将 `<串口>` 换成实际串口名，执行 `idf.py -p <串口> flash monitor` 烧录并查看日志。

1. 关掉原配对手机的蓝牙，给烧好固件的开发板上电。首次配对时同时按住遥控器的主页和菜单键约 3 秒。ESP32-S3 可以先与遥控器配对，再连接 Mac。
2. 在 Mac「系统设置 › 蓝牙」里连接「MiRC Relay」。此时方向键、确定、返回、主页和音量键可以直接使用。
3. 在打包的 MiRC Receiver 菜单栏中勾选「启用 MiRC Relay 蓝牙中继」，允许蓝牙访问。显示「已连接 MiRC Relay」后，接收端负责按键映射和语音。取消勾选或退出程序后使用板上保存的键位（未写入时使用默认键位）。

蓝牙连接不需要地址或令牌，连接期间优先于手机。只使用蓝牙且不希望监听 TCP 时，可在接收端退出后从 `mac/` 运行 `open "build/darwin-arm64/MiRC Receiver.app" --args -ble-only`。

### Android 转发端

```sh
./android/build.sh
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

#### 连接 Android 转发端

1. 在手机的系统蓝牙设置里配对遥控器。MiRC Bridge 会在已配对设备里按名字找它（名字含「遥控器」「Xiaomi RC」或「Mi RC」）。
2. 打开 Mac 上的 MiRC Receiver。菜单栏图标里能看到本机地址，点令牌一项可复制令牌。
3. 打开手机上的 MiRC Bridge，填入 Mac 地址和令牌，点「保存并连接」。转发在前台服务里运行，手机重启后会自动开始转发。小米 9 已通过按键和语音转发测试。熄屏后已确认连接保持，仍需验证熄屏期间的按键和语音转发。

## 使用

以下设置适用于 MiRC Receiver 接管 MiRC HFP、MiRC Relay 或接收 Android 转发时。接收端直接解码遥控器音频，语音识别无需打开系统的蓝牙麦克风。

### 按键映射

菜单栏「按键映射…」（⌘,）可以给每个键选一个动作：
- 预设动作：方向键、Return、Esc、音量、播放暂停等。
- 「自定义按键」：可录 ⌘⌥⌃⇧ 组合键。单独录一个修饰键，就是「按住 ⌘」这类动作，按住期间其他键都带上这个修饰键。

点击「保存」会立即更新 Mac 上的映射。按住不带 ⌘⌥⌃ 的键或音量键时，接收端按系统键盘设置连发。

### 把键位写入 ESP32

原版 ESP32、ESP32-S3 和 ESP32-C3 均需使用 0.3.0 或更新的固件和 Mac 接收端。已有同一分区表的开发板可用 `app-flash` 仅更新应用，保留配对。

1. 在菜单栏勾选原版的「接管 MiRC HFP 按键和语音」或 S3 / C3 的「启用 MiRC Relay 蓝牙中继」，等到显示「已连接」。
2. 打开「按键映射…」，设置键位，点击「写入 ESP32」。这会把窗口当前的全部 12 个键位写入已连接的板子。要让 Mac 接管时也用这套键位，再点「保存」。
3. 看到「已写入 ESP32」后，取消接管或退出接收端。板子会按保存的映射发送 HID 报告，重新上电后仍然有效。重新接管时由 Mac 处理原始按键，不会重复映射。

支持普通键、组合键、单独按住修饰键、媒体键和「不发送」。语音输入在板上对应「不发送」，语音识别和密钥留在 Mac，原版 ESP32 的 HFP 麦克风仍可用。独立模式下的长按连发由系统处理。

要恢复板上默认键位，点击「恢复默认」再点「写入 ESP32」。只点「保存」不会更改板子。

### 语音输入

在「按键映射…」里把语音键设成下面任一种。语音输入时，声音不会送进 BlackHole。

| 模式 | 说明 |
| --- | --- |
| 语音输入（系统识别，实时） | 用 macOS 自带的语音识别，边说边出字，不需要密钥。第一次使用时要允许「语音识别」权限。 |
| 语音输入（DeepSeek） | 松开语音键后，整段发给 DeepSeek 识别再输入。需要在设置里填 DeepSeek 密钥。 |

使用系统识别时，如果简体拼音候选框还开着，请先选字或取消组字，再按语音键。组字期间直接使用语音输入可能丢字。

一句话以「嘿 Siri」开头时会唤起 Siri：
- 系统识别模式：唤醒后由 Siri 使用系统麦克风收音。使用原版 ESP32 时可将系统输入设为 MiRC HFP。使用虚拟麦克风时，将系统输入设为 BlackHole 2ch，接收端会把这次按键剩下的声音转给它。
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

- Android 转发时，令牌和音频在局域网内明文传输，只在可信网络里使用。同一时间只服务一台手机。
- 蓝牙中继模式下只运行一个 MiRC Receiver 实例。实测同时运行多个实例时，macOS 可能暂停投递蓝牙通知。

## 更多

[docs/research.md](docs/research.md) 记录了完整的研究过程，包括 Mac 直连失败的原因、协议细节、真机测试记录、参考项目和待办事项。

[docs/esp32-relay.md](docs/esp32-relay.md) 记录了两种 ESP32 方案的协议、芯片选择、真机测试和待验证事项。

## 许可证

[MIT](LICENSE)。BlackHole（GPL-3.0）和 FFmpeg 由用户自行安装，不随本项目分发。

本项目与小米公司无关。
