# 小米盒子 4S 蓝牙语音遥控器用于 Mac

更新于 2026-12-13。目标是在 Mac 上使用小米盒子 4S 的蓝牙语音遥控器：方向键等按键作为 Mac 按键，语音键的麦克风作为 Mac 的麦克风输入。

**当前状态**　Mac 内置蓝牙无法与这台遥控器直接配对，见[Mac 直连实验](#mac-直连实验)。首选[原版 ESP32 经典蓝牙方案（MiRC HFP）](esp32-relay.md#原版-esp32-独立方案)，Mac 可直接使用键盘和麦克风，也可用 MiRC Receiver [接管按键和语音](esp32-relay.md#接收端接管-mirc-hfp)。已有 ESP32-S3、ESP32-C3 或已 root 的安卓手机时，可参考[三种方案对比](../README.md#选择方案)选择转发方式。

## 使用方法

构建、安装和使用见 [README](../README.md)。

## 测试设备

| 项目 | 实测信息 |
| --- | --- |
| 遥控器 | 小米蓝牙语音遥控器，Mi P/N `D79C100215AC3` |
| 设备标识 | VID `0x2717`，PID `0x32B8`，固件 `1.0.265.27` |
| Mac | macOS 27.2.1，构建版本 `26B131`，蓝牙芯片 `BCM_4388`（PCIe） |
| 本机 CoreBluetooth 标识 | `6A83FB2E-A927-0E1A-5B59-2CA8118E49B7`，仅供这台 Mac 使用 |
| Android 对照机 | 小米 9（`cepheus`），Android 9，MIUI 10 开发版 9.6.27 |
| Android 记录的遥控器地址 | `14:AB:56:xx:xx:xx`，公开地址，用于在日志中定位目标连接 |

## Android 成功配对的对照记录

2026-12-12 在小米 9 上取消旧配对后重新配对，logcat 记录了完整的 `BONDED → NONE → BONDING → BONDED` 过程，确认是新配对。以下为手机时间。

| 手机时间 | 事件 |
| --- | --- |
| 09:13:19.614 | 取消旧配对，`BOND_BONDED => BOND_NONE` |
| 09:13:41.497 | `create_bond`，`BOND_NONE => BOND_BONDING` |
| 09:13:41.550 | 手机发出 SMP Pairing Request（`0x01`） |
| 09:13:41.640 | 收到遥控器 Pairing Response（`0x02`） |
| 09:13:41.820 | 生成 STK，开始加密 |
| 09:13:42.193 | Encryption Change，`status=0`，`encr_enable=1`，密钥长度 16 |
| 09:13:42.271 | 密钥分发完成 |
| 09:13:42.273 | `GATT_Connect` |
| 09:13:42.288 | `BOND_BONDING => BOND_BONDED` |
| 09:13:45.440 | 创建输入设备 `/dev/input/event7` |
| 09:13:49.003 | 首次按键，`keyCode:20`（方向下）。随后上、左、右也都收到 |

配对参数如下：

| 项目 | 手机 | 遥控器 |
| --- | --- | --- |
| IO 能力 | `4`，KeyboardDisplay | `3`，NoInputNoOutput |
| AuthReq | `0x2d`，绑定、MITM、Secure Connections | `0x01`，仅绑定 |
| 结果 | LE Legacy Pairing，Just Works，安全级别 unauthenticated | |

结论：配对由主机发起，遥控器不支持 MITM 和 Secure Connections。加密完成早于 HID 连接，logcat 中看不到加密前的厂商初始化。logcat 不含 ATT 载荷，加密前有一条 `bta_hh_gattc_callback event = 26`，是否对应 ATT 交互仍需 HCI 日志确认。

### Android HCI 日志未取得

- 开发者选项中的 **打开蓝牙数据包日志** 已开启并重启蓝牙，`dumpsys bluetooth_manager` 显示 `mSnoopLogSettingAtEnable = true`。
- `persist.bluetooth.btsnoopenable` 属于 SELinux 类型 `bluetooth_prop`，普通 ADB shell 读出来总是空值，不能用来判断开关状态。应以 `mSnoopLogSettingAtEnable` 为准，它只反映上次开启蓝牙时的设置。
- `/sdcard/btsnoop_hci.log` 不存在，`/data/misc/bluetooth/` 无权读取。
- bugreport 中只有 `FS/data/misc/bluetooth/logs/mi9lab_20261026_*.log` 三个 btsnoop 文件，都是 10 月 26 日的旧记录，不含遥控器地址。`BTSNOOP_LOG_SUMMARY` 解压后共 1417 条记录，09:13 只有 3 条，没有覆盖配对过程，且每包最多保留 255 字节。

如需再试，可在采集结束后关闭手机蓝牙让日志落盘，再导出 bugreport。是否有效尚未验证。原始日志含其他设备数据和配对密钥，只在项目外的临时目录处理。

## Mac 直连实验

在 Mac 蓝牙设置中点击连接后，界面持续转圈，约 10 秒后设备消失。重启后仍能复现。

### 系统日志中的失败过程

2026-12-12 从系统蓝牙设置连接一次，`bluetoothd` 和 `BTLEServer` 日志如下（Mac 时间）。

| Mac 时间 | 事件 |
| --- | --- |
| 09:57:28.229 | 系统蓝牙设置发起连接，会话 `fProgrammaticPairing 1` |
| 09:57:28.581 | LE 连接建立，状态 0 |
| 09:57:28.587 | `[IncomingLTK] keysRequested`，"No security keys found"，加密失败 `status=4803`，`isPairing=0` |
| 09:57:30.058 | `BTLEServer` 识别为 LE HID 键盘 |
| 09:57:31.795 | `Not creating HID device as the link is not encrypted` |
| 09:57:38.620 | 遥控器主动断开（`remotely-initiated`，reason 719），`encrypted:0` |

整个连接期间没有出现 SMP 配对记录。与小米 9 相比，差别在于 Mac 加密失败后没有发出 Pairing Request，遥控器等待约 10 秒后断开。目前没有证据表明遥控器拒绝了 Mac 的配对参数，也没有证据表明需要厂商握手。`keysRequested` 是遥控器发出 Security Request 触发的，还是 Mac 主动用旧密钥加密，日志看不出来。

### PacketLogger 未抓到包

已安装 Additional Tools for Xcode 中的 PacketLogger。最初抓取文件只有 8 条设备信息记录，没有 HCI 包，同一时刻 `bluetoothd` 记录 `liveTracing:0 fileTracing:0`。

2026-12-12 安装了 Apple 的蓝牙日志描述文件 `Bluetooth_macOS.mobileconfig`（来自 Feedback Assistant 的 Profiles and Logs 页面，3 天后过期，Apple 说明要求安装后重启）。10:42:31 `bluetoothd` 记录 `liveTracing:1 fileTracing:1` 和 "Successfully started HCI tracing"，此时尚未重启。PacketLogger 自带命令行工具 `/Applications/PacketLogger.app/Contents/Resources/packetlogger`，实时抓包需要 root：`sudo .../packetlogger convert -o <文件>.pklg`。

### 已做的尝试

| 尝试 | 观察结果 |
| --- | --- |
| 系统蓝牙设置、`IOBluetoothDevicePair`、CoreBluetooth 私有接口 `CBPairingAgent` | 均未建立有效配对 |
| 用 `CBConnectPeripheralOptionDisableLeGATT` 请求暂缓 GATT，连接后立即调用 `pairPeer:` | 连接仍断开，未观察到配对和加密同时成功 |
| 比较 `bluetoothd` 日志 | 系统蓝牙设置对应 `fProgrammaticPairing=1`，测试程序为 `0`。添加蓝牙沙盒权限后仍为 `0`。该差异不能单独证明失败原因 |
| 寻找能触发系统自动配对的 GATT 操作 | 对应用可见的特征和描述符执行读取、订阅，未找到能触发配对的操作。系统可读 HID Report Map（`2A4B`，句柄 `0x002D`），第三方程序定向查询 HID 服务 `1812` 时不可见 |

### 可用的私有配对接口

在本机运行时列出的 `CBPairingAgent` 方法和委托协议如下，参数含义由名称推断，尚未验证。

- 发起配对：`pairPeer:`、`pairPeer:useMITM:`、`pairPeer:options:`
- 回应配对请求：`respondToPairingRequest:type:accept:data:`
- 委托 `CBPairingAgentDelegate`：`pairingAgent:peerDidRequestPairing:type:passkey:`、`peerDidCompletePairing:`、`peerDidFailToCompletePairing:error:`、`peerDidUnpair:`
- `CBCentralManager` 上另有 `startSecurityRequest`

后来的 `--late` 实验实现了 `peerDidRequestPairing`，没有收到任何配对请求。

### D1FF 服务与 A001、A002

Mac 端记录的服务 UUID 为 `0000D1FF-3C17-D293-8E48-14FE2E4DA212`，起始句柄为 `0x0089`。下表中的句柄尚未用 Android 服务发现结果复核。

| 特征 | 声明句柄 | 值句柄 | 属性 | 通知配置描述符（CCCD） |
| --- | --- | --- | --- | --- |
| `A001` | `0x008A` | `0x008B` | `0x14`，无响应写入、通知 | `0x008C` |
| `A002` | `0x008D` | `0x008E` | `0x0C`，有响应或无响应写入 | 未观察到 |

在 3 次连接中共开启 A001 通知 4 次，其中一次在同一条连接上取消后重新订阅。每次开启后约 30–45 ms 都收到相同的 16 字节数据，链路仍未加密。

```text
00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00
```

这说明仅开启通知就能复现全零包。测试程序只调用标准订阅接口，没有向 A001 或 A002 的值句柄发送厂商命令。Android 的配对过程也不需要先访问 D1FF，全零包的含义仍不清楚。

### 实验程序

实验用的 Objective-C 程序 `MiRemotePair`（`main.m`）已在 2026-12-12 改用转发方案后删除。它的几种模式：默认模式请求暂缓 GATT 并主动 `pairPeer:`；`--gatt` 枚举可见服务、读取特征并订阅，记录 ATT 错误；`--vendor` 只探查 D1FF 的 A001 通知；`--late [type]` 常规连接 1 秒后调用 `pairPeer:useMITM:NO`，记录所有配对回调。程序从 WezTerm 运行会因缺少 `NSBluetoothAlwaysUsageDescription` 被 TCC 拒绝（退出码 134），需从系统"终端"运行。

查看一次连接的系统日志：

```sh
/usr/bin/log show --start "<开始时间>" --end "<结束时间>" --style compact --info --debug \
  --predicate 'process == "bluetoothd" OR process == "BTLEServer"' \
  | grep -iE 'LE.Security|encrypt|isPairing|not encrypted|disconnected|reason'
```

### `--late` 实验结果

2026-12-12 10:33 从系统"终端"运行 `./MiRemotePair --late`。

本机读出的接口签名：`pairPeer:useMITM:` 参数为 `(CBPeer *, BOOL)`；委托 `peerDidRequestPairing` 的 `type` 是 `NSInteger`，`passkey` 是对象；`respondToPairingRequest:type:accept:data:` 的 `data` 也是对象。

| Mac 时间 | 连接后 | 事件 |
| --- | --- | --- |
| 10:33:56.771 | | `bluetoothd`：`Registering pairing agent for session "local.mi-rc.pair-…" with programmatic pairing disabled` |
| 10:34:03.729 | | `keysRequested`，"No security keys found"，`status=4803`，`isPairing=0` |
| 10:34:03.837 | +0.000 s | 程序收到连接回调，未配对，未加密 |
| 10:34:04.836 | | `BluetoothUIServer` 启动并登记配对代理，`fProgrammaticPairing 1` |
| 10:34:04.873 | +1.049 s | `bluetoothd` 收到 `CBMsgIdPairingAgentPair`，即 `pairPeer:useMITM:NO` |
| 10:34:06.889 | | `BTLEServer`：`Not creating HID device as the link is not encrypted` |
| 10:34:13.743 | +9.924 s | 遥控器主动断开，reason 719，`encrypted:0` |

`CBMsgIdPairingAgentPair` 之后，`bluetoothd` 和 `BTLEServer` 都没有任何配对、SMP 或 `isPairing=1` 记录。程序也没有收到任何配对委托回调，包括配对请求、完成和失败。

结论：`bluetoothd` 收到了配对请求，但没有执行。它登记本程序配对代理时注明了 "programmatic pairing disabled"，与此前 `fProgrammaticPairing=0` 的观察一致。最可能的原因是第三方程序没有发起配对的权限，请求被静默丢弃。这还没有被直接证实：没有 HCI 包，无法排除控制器发出了 Pairing Request 而遥控器没有回应。系统蓝牙设置的会话有 `fProgrammaticPairing 1`，却同样没有发起配对，说明即使有权限，系统也不会主动为这台遥控器发起配对，原因仍不清楚。

### HCI 抓包结果

2026-12-12 10:47 用 PacketLogger 抓包（此前已装蓝牙日志描述文件，未重启）。两次连接：10:47:33 由系统蓝牙设置发起，连接句柄 `0x0043`；10:47:57 由 `./MiRemotePair --late` 发起，句柄 `0x0044`。两次都在约 10 秒后收到 Disconnection Complete，reason `0x13`（Remote User Terminated Connection）。

两次连接的包序列相同：

1. Enhanced Connection Complete，Mac 为 Central，遥控器为公开地址 `14:AB:56:xx:xx:xx`。
2. 遥控器发起 Exchange MTU（247）；Mac 读取远端版本和 LE 特性。遥控器的 LE 特性包含 LE Encryption。
3. Mac 完成全部 GATT 发现，读取设备信息、HID Information（`0x0027`）、Report Map（`0x002D`）和所有 Report Reference，并写入 Report 的 CCCD（`0x0035`、`0x003C`、`0x0087`），全部成功。唯一的 ATT 错误是 `0x0087` 的 Attribute Not Found（`0x0A`），不是安全类错误。
4. 约 1 秒后读一次 Device Name，此后遥控器没有任何数据，直到断开。

直接解析原始 `.pklg`（不经文本解码）：遥控器两个句柄上的 ACL 包，L2CAP 通道只有 `0x0004`（ATT），另有 3 个是 Report Map 长响应的续传分片，没有 `0x0006`（SMP）。全程没有 HCI LE Start Encryption（`0x2019`）、LTK Request、LTK Reply 或 Encryption Change。

结论：

- macOS 在两种方式下都没有尝试加密或配对，`--late` 的 `pairPeer:useMITM:NO` 没有产生任何空中包。
- 遥控器没有发 Security Request，也没有用 ATT 安全错误拒绝访问。它等主机发起配对，约 10 秒没等到就断开。
- `keysRequested` 和 `status=4803` 是 `bluetoothd` 本机查密钥失败的结果，没有对应的 HCI 加密命令。之前"Mac 用已存密钥尝试加密失败"的说法不对。
- 系统蓝牙设置的会话有 `fProgrammaticPairing 1`，日志中却没有 `CBMsgIdPairingAgentPair`。`--late` 明确发出了这条消息但被忽略。"programmatic pairing disabled" 是否就是根因，尚未证实。

### 阳性对照：HyeKu KB3 键盘

2026-12-12 10:55 用 PacketLogger 抓包，从系统蓝牙设置配对一台未与 Mac 配对过的 BLE 键盘 HyeKu KB3（随机地址，连接句柄 `0x0049`）。抓包能完整记录 SMP，说明此前遥控器抓包里没有 SMP 不是抓包配置的问题。

| Mac 时间 | 事件 |
| --- | --- |
| 10:55:43.002 | 连接建立，Mac 为 Central |
| 10:55:43.1–44.5 | 与遥控器相同的 GATT 发现：服务、设备信息、HID 特征和描述符 |
| 10:55:44.527 | Mac 读 Report Map（句柄 `0x0030`） |
| 10:55:44.557 | 键盘返回 Error Response，`0x0F` Insufficient Encryption |
| 10:55:44.557 | 同一毫秒，Mac 发出 SMP Pairing Request |
| 10:55:44.646 | Pairing Random 交换完成，Mac 发 LE Start Encryption（`0x2019`） |
| 10:55:44.739 | Encryption Change，已加密，密钥长度 16 |
| 10:55:44.797–.814 | 双向密钥分发（LTK、IRK、身份地址） |
| 10:55:44.874 | 加密后用 Read Blob 重新读取 Report Map，随后写入 CCCD |

配对参数：

| 项目 | Mac（发起方） | KB3 | 小米遥控器（小米 9 记录） |
| --- | --- | --- | --- |
| IO 能力 | `0x04` KeyboardDisplay | `0x03` NoInputNoOutput | `3` NoInputNoOutput |
| AuthReq | `0x2D` 绑定、MITM、SC、CT2 | `0x01` 仅绑定 | `0x01` 仅绑定 |
| 结果 | LE Legacy Just Works | | |

Mac 发出的 Pairing Request 与小米 9 的参数相同，KB3 的回应与遥控器相同。

`bluetoothd` 日志（10:55:42–10:55:45）：

- 连接时同样出现 `keysRequested`、"No security keys found"、`status=4803`、`isPairing=0`，与遥控器相同。这一步对两台设备都无害，不是遥控器失败的原因。
- 10:55:44.559 `Received "Just Works" pairing request`，随后发 `CBMsgIdPairingAgentPairingRequested` 给系统蓝牙设置的会话，10:55:44.560 `Accepting pairing request`。全程没有 `CBMsgIdPairingAgentPair`，配对由协议栈收到 ATT 安全错误后自动发起，不是应用显式请求的。
- 10:55:44.709 `isPairing=1`，加密成功；10:55:44.784 `smpPairingCompleted status=0`。

结论：

- 这次对照中，触发配对的是外设返回的 ATT 安全错误，不是应用请求。一次对照不能证明 macOS 只有这一种触发方式。
- 遥控器在 Mac 访问过的属性上都没有返回安全错误，所以没有触发配对。遥控器则在等主机主动配对（小米 9 的做法），约 10 秒后断开。
- 双方 IO 能力和 AuthReq 与 KB3 一致，Mac 发起后遥控器很可能能完成配对，但尚未验证。
- 第三方程序的 `pairPeer:` 被 `bluetoothd` 忽略（"programmatic pairing disabled"），目前没有可用的主动触发办法。

#### 遥控器上 Mac 没有读过的特征

从系统蓝牙设置那次连接（句柄 `0x0043`）的原始包整理。Mac 读了 Report Map 和所有 Report Reference 描述符，但没有读过任何 Report 的值：

| 值句柄 | UUID | 属性 | Mac 是否读过 |
| --- | --- | --- | --- |
| `0x0020` | `2A23` System ID | 读 | 否 |
| `0x0022` | `2A2A` 认证数据 | 读 | 否 |
| `0x002B` | `2A4E` Protocol Mode | 读、无响应写 | 否 |
| `0x002F` | `2A22` Boot Keyboard Input | 读、通知、写 | 否 |
| `0x0032` | `2A32` Boot Keyboard Output | 读、写 | 否 |
| `0x0034`、`0x0038`、`0x003B`、`0x003F`、`0x0042`、`0x0046` | `2A4D` Report | 读，多数带通知 | 否 |
| `0x0046` 之后到约 `0x0088` | `2A4D` Report | 未解析 | 否 |

抓包中 Report Reference 一直读到句柄 `0x0088`（报告 ID `0x0A`、`0xE0`–`0xEE`、`0xF1` 等），实际 Report 特征多于上表。分片的 Read By Type 响应没有完全解析，上表不全。

这些值是否要求加密还不知道。如果某个 Report 读取会返回 `0x05` 或 `0x0F`，就可能是一个触发点。第三方程序看不到 HID 服务 `1812`，不能用 CoreBluetooth 去读。

## Android 中转方案

2026-12-12 改为由小米 9 连接遥控器，再把按键转发到 Mac。传输走 Wi-Fi 局域网。语音键要转发遥控器麦克风的音频。第一步只在 Android 端验证按键和语音能否收到。

当时的验证程序后来改成了现在的转发端（见"Android 转发端"）。`android/build.sh` 用 SDK 命令行工具构建（不用 Gradle），生成 `MiRCBridge.apk`。安装前需要在 MIUI 开发者选项中开启"USB 安装"。程序记录遥控器每个按键事件，并订阅非 HID 服务的全部通知，原始数据写入手机的 `Android/data/local.mirc.bridge/files/notify-*.txt`（这些文件已在整理时删除，现版本不再写）。Android 不允许应用写 HID 服务（`1812`）的 CCCD（`writeDescriptor() - permission check failed!`，且没有回调），所以程序跳过 HID 服务。

### 按键

遥控器配对后生成 `/dev/input/event7`，Activity 的 `dispatchKeyEvent` 能直接收到，设备 VID `0x2717`、PID `0x32B8`：

| 按键 | keyCode | scanCode |
| --- | --- | --- |
| 上 | `KEYCODE_DPAD_UP`（19） | 103 |
| 下 | `KEYCODE_DPAD_DOWN`（20） | 108 |
| 右 | `KEYCODE_DPAD_RIGHT`（22） | 106 |
| 确认 | `KEYCODE_ENTER`（66） | 28 |
| 语音 | `KEYCODE_F5`（135） | 63，按住时约每 50 ms 一次重复 |

| 左 | `KEYCODE_DPAD_LEFT`（21） | 105 |
| 返回 | `KEYCODE_BACK`（4） | 158 |
| 主页 | `KEYCODE_MOVE_HOME`（122） | 102 |
| 音量加 | `KEYCODE_VOLUME_UP`（24） | 115 |
| 音量减 | `KEYCODE_VOLUME_DOWN`（25） | 114 |

菜单键和电源键在本次测试中没有收到事件。

### 语音

- 按住语音键约 2 秒说话，只收到 `KEYCODE_F5` 的按下、重复和松开，没有其他输入事件。
- 同时订阅了 A001、Battery Level 和 Service Changed。整个过程中只有订阅 A001 时那一包 16 字节全零，没有任何音频通知。
- 遥控器 HID Report Map（147 字节，root 读取 `/sys/bus/hid/devices/0005:2717:32B8.0003/report_descriptor`）只定义了 Report ID `0x01`（键盘）和 `0xF1`（消费类按键），没有音频报告。GATT 中另有十几个 Report 特征（Report Reference 中的 ID `0x0A`、`0xE0`–`0xEE` 都是 Feature 类型），它们和 Report Map 不对应，用途未知。
- 另有服务 `0000D0FF-3C17-D293-8E48-14FE2E4DA212`，特征 `FFD1`–`FFD8`、`FFF1`、`FFF2`、`FFE0`，都没有通知属性，像是 Realtek 的 OTA 或调试服务。

结论：遥控器在当前连接下不会自动发送音频。音频很可能要由主机先发厂商命令开启，或者走 Android 应用看不到的 HID Report。需要在按住语音键时抓 HCI 包，看空中有没有音频数据、走哪个句柄。

### Android btsnoop 抓包（语音键）

2026-12-12 11:37 用 root 设置 `persist.bluetooth.btsnoopenable true` 并重启蓝牙。MIUI 把抓包写到 `/sdcard/MIUI/debug_log/common/btsnoop_hci.log`（不是 `/data/misc/bluetooth/logs/`），只有 root 能读。2026-12-12 整理项目时已关闭抓包（`persist.bluetooth.btsnoopenable false`）并删除抓包文件。

遥控器发来的通知：

| 句柄 | Report ID 和类型（Report Reference） | 内容 | 次数 |
| --- | --- | --- | --- |
| `0x0034` | `0x01` Input | 键盘报告，按键 | 26 |
| `0x0042` | `0x05` Feature，带通知属性 | 20 字节，11:38:52.341 首字节 `01`，11:38:58.164 首字节 `00` | 2 |

`0x0042` 的两次通知正好在按住和松开语音键时，与 [vibecoding-voice 的适配记录](https://github.com/mac20777/vibecoding-voice/blob/main/docs/xiaomi-remote-adaptation-notes.md) 中同型号遥控器（VID `0x2717`、PID `0x32B8`）的语音控制通道一致：首字节 `01` 表示语音开始，`00` 表示结束。该记录中音频走紧随其后、间隔 4 的三个句柄轮流发送，每包 60 字节，内含一帧 57 字节 mSBC（16 kHz 单声道，每帧 7.5 ms），不需要向遥控器写厂商命令。本机对应的应是 `0x0046`、`0x004A`、`0x004E`（Report ID `0x06`–`0x08`），尚未验证。

系统 HID 服务只写了三个 CCCD：`0x0030`（Boot Keyboard Input）、`0x0035`（Report `0x01`）、`0x003C`（Report `0x03`），`0x0046` 等句柄的 CCCD 从未开启。普通应用不能写 HID 服务的 CCCD，需要 `BLUETOOTH_PRIVILEGED` 权限。

### 开启全部 HID 通知后仍无音频

2026-12-12 13:20 用 Magisk 模块 `mirc_bridge`（[android/magisk/](../android/magisk/)）把验证程序装到 `/system/priv-app` 并加入 `BLUETOOTH_PRIVILEGED` 白名单，重启后权限为 `granted=true`。改用 `autoConnect` 连接，避免遥控器休眠时 30 秒超时（`status=133`）。

13:25 的测试（btsnoop 覆盖整个过程）：

- ATT MTU 协商为 247，连接间隔 45 ms、从机延迟 0，此后没有连接参数更新。
- HCI 确认程序向 `0x0004`、`0x0011`、`0x0030`、`0x0035`、`0x003C`、`0x0043`、`0x0047`、`0x004B`、`0x004F`、`0x0056`、`0x0087`、`0x008C` 写入 `01 00`，全部收到 Write Response。也就是说，Report `0x05`–`0x08` 的通知都已开启。
- 按住语音键 4 次，每次 `0x0042` 都收到开始（首字节 `01`）和结束（`00`）通知，同时 `0x0034` 收到键盘报告 `00 00 3E …`（F5）。
- 没有任何音频通知。`0x0046`、`0x004A`、`0x004E` 一包都没有。

结论：只开启 CCCD 不足以让遥控器发送音频。之前根据 vibecoding-voice 记录得出的推断不成立，或者不适用于这台遥控器的固件。音频句柄、编码和麦克风启动方式都尚未确认。

13:29 在订阅完成后调用 `requestConnectionPriority(CONNECTION_PRIORITY_HIGH)`。HCI 显示 LE Connection Update 生效，间隔从 45 ms 改为 15 ms，从机延迟 0，超时 20 s。13:30:50 和 13:30:53 两次按住语音键，`0x0042` 照常收到开始、结束通知，仍然没有任何音频包。连接间隔不是原因。

参考资料中的其他协议：[remote-bridge-hub](https://github.com/xxb26553663-star/remote-bridge-hub) 对 RC003 使用 ATVV 服务 `AB5E0001-5A21-4F05-BC7D-AF01F617B664`，先写 GET_CAPS `0A 01 00 00 03 03`，再写 MIC_OPEN `0C 00`，音频为 IMA ADPCM。这台遥控器的 GATT 中没有 AB5E 服务，不能直接套用。

### 对照 MiControl 与 mi-ao

2026-12-12 阅读了 [MiControl](https://github.com/Lucasmantou/MiControl)（Windows，支持 RC001 和 RC003）和 [mi-ao](https://github.com/fanxeon/mi-ao)（macOS，已验证小米蓝牙遥控器 2 Pro 固件 2671）。两者的语音都走标准 ATVV：

| 项目 | 内容 |
| --- | --- |
| 服务 | `AB5E0001-5A21-4F05-BC7D-AF01F617B664`，TX `AB5E0002`、音频 `AB5E0003`、控制 `AB5E0004` |
| 启动 | 订阅音频和控制通知，写 GET_CAPS `0A 01 00 00 03 03`，收到能力 `0B …` 后，按住语音键时写 MIC_OPEN `0C 00` |
| 音频 | IMA/DVI ADPCM，16 kHz，每帧 120 字节；固件约 5–6 秒后停止推流，需要周期写 MIC_EXTEND（`0x0E`） |
| 身份 | 同为 VID `0x2717`、PID `0x32B8`，设备名同为"小米蓝牙语音遥控器" |

两个项目都在 macOS 或 Windows 上直接配对使用遥控器。mi-ao 在 macOS"系统设置 → 蓝牙"中同时长按菜单键和主页键配对。

这台遥控器的完整 GATT（小米 9 在 09:13 加密后的服务发现，已解析重组后的原始包）：

| 句柄 | 服务 |
| --- | --- |
| `0x0001`–`0x0004` | `1801` GATT |
| `0x0005`–`0x000D` | `1800` GAP |
| `0x000E`–`0x0011` | `180F` Battery |
| `0x0012`–`0x0024` | `180A` Device Information |
| `0x0025`–`0x0088` | `1812` HID |
| `0x0089`–`0x008E` | `0000D1FF-3C17-D293-8E48-14FE2E4DA212`（A001、A002） |
| `0x008F`–`0xFFFF` | `0000D0FF-3C17-D293-8E48-14FE2E4DA212`（`FFD1`–`FFD8`、`FFF1`、`FFF2`、`FFE0`），`0x00A1` 之后没有属性 |

没有 AB5E 服务。VID、PID 和设备名相同，但协议不同：这台遥控器固件为 `1.0.265.27`，Model Number 为 `Model XiaoMi`，制造商为 `Realtek BT`。两个参考项目的语音流程不能直接套用，ATVV 的 `0C 00`、GET_CAPS 等命令也不应写到 A002 或 HID 报告上。

另外，Mac 直连时也看过这台遥控器的服务表（起始句柄 `0x0089` 的 D1FF 与 Android 一致），同样没有 AB5E。mi-ao 能在 macOS 上直接配对，是因为它的遥控器型号不同，不能说明这台也能在 macOS 上配对。

参考项目对按键有可用的启发：菜单键是键盘 Usage `0x65`，电源键 `0x66`，都在 Report `0x01`（句柄 `0x0034`）里。Activity 没收到这两个键的 KeyEvent，可以改为解析 `0x0034` 的原始通知。

### 只读探测 HID 报告与 D0FF

2026-12-12 13:41 用特权验证程序读取 HID、Battery、D1FF、D0FF 中所有可读特征（跳过 Report Map），只读不写。修复了重复 MTU 回调打乱请求队列的问题：发现服务后延迟 500 ms 再发第一个请求。

Report 值句柄与 Report Reference 的对应（Report Reference 在值句柄后 1–2 个句柄）：

| 值句柄 | Report ID | 类型 | 读取结果 |
| --- | --- | --- | --- |
| `0x0034` | `0x01` | Input | 错误 `0x80` |
| `0x0038` | `0x02` | Output | 错误 `0x0A` |
| `0x003B` | `0x03` | Input | 错误 `0x0A` |
| `0x003F` | `0x04` | Feature | 错误 `0x80` |
| `0x0042` | `0x05` | Feature（带通知） | 错误 `0x80`；语音键开始、结束时通知 `01…`、`00…` |
| `0x0046`、`0x004A`、`0x004E` | `0x06`–`0x08` | Feature（带通知） | 错误 `0x0A` |
| `0x0052` | `0x09` | Output | 错误 `0x0A` |
| `0x0055` | `0x0A` | Feature | 错误 `0x0A` |
| `0x0059` | `0xE0` | Feature | `27 17 32 B8 36 04 64 19 A2 00 00 00`（前 4 字节为 VID `0x2717`、PID `0x32B8`，大端） |
| `0x005C` | `0xE1` | Feature | `00 00 00 00 00 20` |
| `0x0062` | `0xE3` | Feature | `02` |
| `0x0065` | `0xE4` | Feature | `00 00 01` |
| `0x006B` | `0xE6` | Feature | `00` |
| `0x0071` | `0xE8` | Feature | `01 00 00 00 20 04 00 00 00 00 10 00 01` |
| `0x0077` | `0xEA` | Feature | 8 字节全零 |
| `0x007A` | `0xEB` | Feature | `00 00 30` |
| `0x0080` | `0xED` | Feature | `00` |
| `0x005F`、`0x0068`、`0x006E`、`0x0074`、`0x007D`、`0x0083` | `0xE2`、`0xE5`、`0xE7`、`0xE9`、`0xEC`、`0xEE` | Feature | 错误 `0x0A` |
| `0x0086` | `0xF1` | Input | 错误 `0x80` |

其他：HID Information `00 00 00 01`，Protocol Mode `01`（Report 模式），电量 `0x64`（100%）。D0FF 服务：`FFD2` = `14 AB 56 59 C9 34`（遥控器地址），`FFD3` = `01 90 10 D8`，`FFD4` = `63 00 00 20`，`FFD5` 为空，`FFF1` = `05 01 00 07 00 08 00 00 F0 0F 00 00`，`FFE0` = `00 00 00 01 01 00 00 00 01 90 10 D8 63 00 00 20`（后 8 字节与 `FFD3`、`FFD4` 相同）。D0FF 看起来是 Realtek 的 OTA 和设备信息服务。

结论：`0xE0`–`0xEE` 是一组厂商 Feature 报告，像是配置或状态寄存器，含义未知。没有哪个可读值直接说明如何启动麦克风。音频候选 `0x06`–`0x08` 不可读，只能等通知。启动方式仍需从原装电视盒子的成功语音会话中获取。

### 开麦命令（来自小米电视系统蓝牙 APK）

[esp32s3-n16r8-remote-bridge](https://github.com/feixu0530/esp32s3-n16r8-remote-bridge) 的取证记录（`dev/docs/xiaomi-gen1-capture.md` §5.15）静态分析了小米电视（MiTV4A）的 `/system/app/Bluetooth/Bluetooth.apk`，类 `com.xiaomi.mitv.settings.bluetooth.BleRemoteControllerService`：

| HID Report 实例 | Report ID | 本机句柄 | 用途 |
| --- | --- | --- | --- |
| 0 | `0x01` | `0x0034` | 键盘报告，`value[2] == 0x3E` 为语音键 |
| 3 | `0x04` | `0x003F` | 开麦开关，可读写、无通知 |
| 4 | `0x05` | `0x0042` | 20 字节语音控制，`data[0]` 为 `01`/`00` |
| 5–7 | `0x06`–`0x08` | `0x0046`、`0x004A`、`0x004E` | 音频 |

电视在语音键按下时向 Report ID 4 写 20 字节：开麦 `00 00 00 80 01 00 …`（其余补零），松开时写 `00 00 00 80 00 00 …` 关麦。之后遥控器在 Report ID 6–8 轮流发送 60 字节报告：`byte0` 状态、`byte1` 为 mSBC H2 头（`08`→`38`→`C8`→`F8`）、`byte2..58` 为 57 字节 mSBC 帧（同步字节 `0xAD`），16 kHz 单声道，每帧 7.5 ms。该项目在 PID `0x32BA` 的一代遥控器上真机验证，两次按住共收到并解码 372 帧。电视代码把 Realtek `0x32B8` 列为已知音频型号。

本机 `0x003F` 的 Report Reference 为 `04 03`（Report ID 4，Feature），属性 `0x0A`（读、有响应写），与该布局一致。此前在本机上读取 `0x003F` 返回 `0x80`。

验证程序已实现：收到 `0x0042` 开始通知时写开麦命令，结束通知时写关麦命令；写入串行，退出时补发关麦；记录 60 字节帧数。

### 真机收到遥控器音频

2026-12-12 13:50 在小米 9 上按住语音键约 3 秒：

| 时间（连接后） | 事件 |
| --- | --- |
| 22.425 s | `0x0042` 开始通知 `01 00 …`，`0x0034` 收到 F5 |
| 22.455 s | 向 `0x003F` 写开麦 `00 00 00 80 01 …`，`status=0` |
| 22.520 s | 第一个 60 字节音频帧（开麦后 65 ms） |
| 25.661 s | `0x0042` 结束通知，本次共 419 帧 |
| 25.726 s | 写关麦 `00 00 00 80 00 …`，`status=0` |

- 帧分布：`0x0046` 140、`0x004A` 140、`0x004E` 139。
- 419 帧 `byte0` 全为 `0x01`，`byte2` 全为 `0xAD`，`byte59` 全为 `0x00`，H2 序列 `08→38→C8→F8` 没有间断，即没有丢帧。
- 3140 ms 内 419 帧，约 7.5 ms 一帧，与 mSBC 16 kHz 一致。
- 取每帧 `byte2..58` 拼接，`ffmpeg -f sbc` 解码为 16 kHz 单声道 PCM，时长 3.14 s，平均音量 -20.0 dB，峰值 -2.4 dB。用户试听确认清晰。

结论：开麦命令在这台 PID `0x32B8` 的遥控器上有效。MTU 247、连接间隔 15 ms 足够，不需要其他初始化。

### macOS 直连参考项目

2026-12-12 检查了三个在 macOS 或 Windows 上直连同名遥控器的项目，看能否让 Mac 不经手机直接收语音：

| 项目 | 平台 | 语音来源 | 能否用于这台遥控器 |
| --- | --- | --- | --- |
| [codex-wand](https://github.com/jinsihou19/codex-wand) | macOS | CoreBluetooth 连接 ATVV 服务 `AB5E0001`，写 MIC_OPEN，ADPCM 解码，写入自带的 BlackHole 驱动 | 否。只认 ATVV 服务，设备档案 `xiaomi-arn9.json` 虽然 PID 同为 `0x32B8`，但实测走 ATVV |
| [MiRemote](https://github.com/PlainWorkshop/MiRemote) | macOS | `retrieveConnectedPeripherals(withServices: [AB5E0001])`，ATVV + ADPCM，自带 HAL 驱动"MiRemote"作为麦克风 | 否。同样只认 ATVV |
| [vibecoding-voice](https://github.com/mac20777/vibecoding-voice) | Windows | 用 USBPcap 被动抓 USB 蓝牙适配器的 HCI 流量，从中解析 ATT 通知拿 60 字节 mSBC | 协议与这台相同，但取数方式依赖 USB 蓝牙适配器和 Windows 抓包驱动，不适用于 Mac 内置蓝牙 |

两个 macOS 项目都要求遥控器先在"系统设置 → 蓝牙"中配对成功，再用 CoreBluetooth 访问 ATVV 服务。对这台遥控器有两个缺口：

1. **配对**：Mac 内置蓝牙从不向这台遥控器发起配对（见 HCI 抓包和阳性对照），第三方程序的 `pairPeer:` 被忽略。不配对就不加密，`BTLEServer` 不创建 HID 设备，遥控器约 10 秒后断开。
2. **语音通道**：这台的语音走 HID Report 4（开麦）和 6–8（音频），不在 ATVV 上。CoreBluetooth 不让第三方程序访问 HID 服务 `1812`。即使配对成功，这些报告也不在 147 字节的 Report Map 中，IOHID 是否会暴露它们、能否用 `IOHIDDeviceSetReport` 写 Report 4 都未验证。

结论：三个项目都没有提供适用于这台遥控器的 Mac 直连路径。直连需要先解决配对，再验证 IOHID 能否读写未在 Report Map 中声明的报告，两步都没有现成方案。MiRemote 的 HAL 驱动和 codex-wand 的 BlackHole 驱动说明，Mac 端做虚拟麦克风是可行的。

## Mac 接收端（Go + MyGo）

代码在 `mac/`，纯 Go，`CGO_ENABLED=0`。通过 purego 调用 Homebrew 的 libavcodec 解 mSBC，调用 AudioQueue 输出到 BlackHole 2ch，调用 CGEvent 发按键。界面是 MyGo 菜单栏图标，无 Dock 图标。

- 构建：`cd mac && ./build.sh`（打包后按 bundle 标识重签名，重建后辅助功能授权不丢），产物 `mac/build/darwin-arm64/MiRC Receiver.app`。命令行调试：`go run . -dry-keys`。
- 协议：TCP 47800，帧格式 `[类型 u8][长度 u16 大端][内容]`。0 心跳（手机每秒一次，5 秒无数据断开）、1 令牌（第一帧）、2 按键（`0x0034` 的 8 字节报告）、3 音频（60 字节原始报告）、4 语音键（1 按下 / 0 松开）。
- 令牌保存在 `~/.config/mirc/token`，菜单里可点击复制。
- 按键：菜单栏"按键映射…"（⌘,）打开设置窗口（MyGo 原生 UI，`mac/settings.go`）。每个遥控器键可选预设动作（方向键、Return、Esc、空格、Tab、Home/End/翻页、F5、音量、静音、播放暂停、上一曲/下一曲、不发送），或「自定义按键」：点录制框后按任意一个键，可带 ⌘ ⌥ ⌃ ⇧（字母、数字、符号、方向键、F 键都行；Esc、Tab 用预设）。录制框是 `mac/keyrecorder.go` 自己实现的，因为 MyGo 的 ShortcutRecorder 不收不带修饰键的字母数字；录制期间暂时撤掉应用菜单，⌘Q、⌘W 这类也能录。旧文件里的 `custom` 读取时当作 `key`。只按修饰键再松开（如单独 ⌘，或 ⌘⇧ 一起）录成"按住修饰键"（accelerator 写作 `Super`、`Super+Shift`）：遥控器按下时发左侧修饰键的 flagsChanged 事件（keycode 55/56/58/59），松开时放开；按住期间其他映射的按键会带上这些修饰键（遥控器 ⌘ + 遥控器 J = ⌘J），多个键按住同一修饰键按计数放开，不连发。保存到 `~/.config/mirc/keymap.json`，立即生效。默认：方向键、确定→Return、返回→Esc、主页→Home、音量加减；菜单、电源、语音不发送。按住时修改映射，松开仍按按下时的动作发送。发按键需要"辅助功能"权限。断线时释放所有按住的键。长按连发（`mac/repeat.go`）：遥控器按住期间只发一次按下，Mac 对模拟事件也不自动连发，所以接收端自己补发：不带修饰键或只带 ⇧ 的单键和音量加减，按住超过系统"重复前延迟"后按"按键重复"速率重发 keyDown（带 autorepeat 标记），读自全局 defaults `InitialKeyRepeat`/`KeyRepeat`（单位 15 ms），每次按下重新读取；带 ⌘⌥⌃ 的快捷键和播放、静音等媒体键不连发。测试：`go test .`（映射解析、保存读取、按住改映射、连发与不连发、自定义按键录制、设置窗口无头测试）。
- 音频：只在语音键按下期间接收，校验首字节 `01`、H2 序号和 mSBC 同步字节 `AD`，每帧必须解出 120 个采样，否则记为异常帧。按 H2 序号检测丢帧，用静音补齐；缓冲预填 22.5 ms，超过 150 ms 丢旧数据。
- 语音键默认把声音送入 BlackHole。在「按键映射…」中可为语音键选择以下两种语音输入方式，都不发送语音键的按键事件，也不把声音送入 BlackHole。
  - 「语音输入（系统识别，实时）」使用 macOS Speech 识别普通话（`zh-CN`），无需密钥，首次按下语音键时需允许「语音识别」权限。请使用打包的 .app，权限说明由 `mac/mygo.json` 写入 Info.plist。按住说话时，`mac/speech.go` 根据识别结果在当前焦点实时输入和修正文字。系统识别可能需要联网，识别失败或断线时保留已输入的文字。
  - 「语音输入（DeepSeek）」需填写 DeepSeek 密钥。松开语音键后，`mac/asr.go` 在内存中生成 WAV，按松键顺序发给 DeepSeek 识别并把文字输入当前焦点。短于 0.3 秒的录音会丢弃，每段最多识别前 120 秒。密钥保存在 `~/.config/mirc/deepseek_key`（权限 `0600`），切换到其他模式后可清空密钥并保存以删除文件。
  - 「嘿 Siri」：一句话以「嘿 Siri」开头（也认「嗨/黑 Siri」「Hey/Hi Siri」）时，`mac/wake.go` 用 `open -b com.apple.siri.launcher` 唤起 Siri。
    - 系统识别模式：确认是唤醒词之前不打字；确认后本次按键剩下的声音改送 BlackHole，由 Siri 从虚拟麦克风收音（系统默认输入需为 BlackHole 2ch），不打字也不按回车。下次按键恢复识别输入。
    - DeepSeek 模式：松键后才识别，无法中途切换声音，改为等 1 秒后把唤醒词后面的话打进 Siri 输入框并按回车。
- 2026-12-12 用户确认系统识别模式可用，能实时输入文字。
- 2026-12-13 用户确认 DeepSeek 语音输入正常，Siri 唤醒和收音测试通过。
- 在 `mac/` 运行 `go test -race .` 可验证语音路由与补帧、WAV 编码、识别请求与错误处理、实时输入的逐字符修正、UTF-16 分块输入、唤醒词匹配与唤醒后的声音切换，以及设置窗口保存密钥和映射的行为。测试使用模拟的系统识别会话和本地 HTTP 测试服务，不申请语音识别权限。
- 同一时间只服务一台手机。新连接等旧连接释放按键、清空音频后才接管。
- FFmpeg 结构体偏移按 libavcodec 63、libavutil 61 量出，主版本不符时程序拒绝启动。`go vet` 对 C 内存指针转换报 "possible misuse of unsafe.Pointer"，这些指针来自 FFmpeg/AudioQueue，不受 Go GC 管理，属于预期警告。
- 令牌和音频在局域网内明文传输，只在可信网络使用。
- 2026-12-12 用模拟手机程序（已删除）对打包的 .app 测试，419 帧全部收到，BlackHole 回录平均 −22.1 dB、峰值 −2.4 dB，与原始 −20.0 / −1.8 dB 相近；每 50 帧丢 1 帧时统计丢失 8 帧，正确；错误令牌被拒绝；两台模拟手机重叠连接时后者接管；语音键外的音频和同步字节错误的帧被丢弃；按住"上"时断线，按键被释放。

### 系统语音输入的组字、长句修正和断线测试

2026-12-13，ESP32-S3 蓝牙中继、单实例 MiRC Receiver、macOS 简体拼音和原生 `NSTextView`。使用临时配置选择系统识别，未调用 DeepSeek。测试窗口预先写入「【保留】」，把收到的文字和退格事件重放得到的预期结果与实际文本比较。两次长句测试朗读相同内容，接收端均未报告丢帧或异常帧。

- **拼音组字中，未通过。** 输入 `nihao`，候选框打开时直接按住语音键。首个语音输入事件到达时，窗口确认仍在组字。35 次文字插入和 5 次退格对应的预期结果为 37 个字，实际只新增 5 个字。退格期间拼音组字范围逐渐缩短，原有「【保留】」未被删除。
- **简体拼音未组字，通过。** 不输入拼音，直接说同一句话。30 次文字插入、2 次退格后，实际新增的 37 个字与预期完全一致，用户确认文字正常。
- **识别途中断线，通过。** 窗口已输入 3 个字时复位 S3。约 4 秒后接收端检测到断线，复位后约 7.5 秒重新接管。期间窗口未收到迟到的插入或退格事件，中断期间的音频未补传。重连后两段语音分别解码 1064 帧和 511 帧，丢失、异常均为 0。三段累计新增 24 个字，与输入事件重放结果一致。用户确认新文字正常接在断线前的文字之后。

## Android 转发端

代码在 `android/src/local/mirc/bridge/`：`BridgeService.java` 是前台服务，连接遥控器并转发；`Relay.java` 负责 TCP；`MainActivity.java` 只做设置和日志显示；`BootReceiver.java` 开机启动服务（已保存过 Mac 地址时）。也可以用 `adb shell am start -n local.mirc.bridge/.MainActivity --es host <IP> --es token <令牌>` 写入设置。

- 订阅全部 HID 通知（需要 priv-app 的 `BLUETOOTH_PRIVILEGED`）。转发 `0x0034` 按键报告、`0x0042` 语音键状态、`0x0046/4A/4E` 的 60 字节音频。
- 语音键按下时写开麦命令，松开时写关麦命令。写入失败最多重试 3 次，下次按键再重置。停止服务时写关麦并最多等 500 ms 再关闭连接。
- 遥控器断开时向 Mac 发送"全部松开"和"语音结束"。
- TCP 断线后每 2 秒重连，空闲 1 秒发心跳。队列上限 300 帧（约 2 秒语音），超过就丢弃并提示。
- 熄屏运行：前台服务加常驻通知（可在通知上停止），持有 `PARTIAL_WAKE_LOCK` 和 `WIFI_MODE_FULL_HIGH_PERF` Wi-Fi 锁。改成服务前，熄屏后 Wi-Fi 休眠，Mac 连接要等手机亮屏才恢复。

2026-12-12 16:14–16:18 真机端到端测试（小米 9 经 Wi-Fi 到 Mac 上的 MiRC Receiver.app）：

- 11 个键（上下左右、确定、返回、主页、音量±、菜单、电源）全部到达 Mac，按下和松开成对。用户确认按键在 Mac 上生效，选 "BlackHole 2ch" 作麦克风能录到遥控器的声音。
- 7 次语音，最长一次按住 12.5 秒，收到 1646 帧（12.34 秒），0 丢失、0 异常。遥控器在整个按住期间持续推流，没有出现 5–6 秒后停止的情况。
- 手机日志显示遥控器的按键报告（`0x0034` 松开）和控制报告（`0x0042` 结束）在同一毫秒到达，较短的几段只是按住时间短，不是被截断。

2026-12-12 16:42 前台服务版本：手机熄屏 60 秒后，到 Mac 的 TCP 连接和遥控器连接都保持着。

## 参考项目

2026-12-12 查阅过的开源项目。正文各节里引用的细节都出自这里。

| 项目 | 平台 | 内容 | 对本项目的用处 |
| --- | --- | --- | --- |
| [feixu0530/esp32s3-n16r8-remote-bridge](https://github.com/feixu0530/esp32s3-n16r8-remote-bridge) | ESP32-S3，BLE 转 USB | `dev/docs/xiaomi-gen1-capture.md` §5.15 静态分析小米电视 MiTV4A 的 `Bluetooth.apk`，给出 Report ID 4 开麦命令和 Report 5–8 的用途；固件在 `dev/firmware/bridge/main/br_hid.c`、`br_voice.c`。在 PID `0x32BA` 上验证过。向 A002 写 ATVV 式的 `0C 00 02` 会让遥控器断开 | 开麦命令的来源，本项目语音能用全靠它 |
| [mac20777/vibecoding-voice](https://github.com/mac20777/vibecoding-voice) | Windows | 用 USBPcap 抓 USB 蓝牙适配器的 HCI。`docs/xiaomi-remote-adaptation-notes.md`、`docs/xiaomi-remote-windows.md` 记录同型号（PID `0x32B8`）的 mSBC 60 字节音频格式，句柄比本机小 `0x1D` | 确认音频格式和语音控制通道。它的抓包里没有主机写入，曾误导我们以为只订阅就有音频 |
| [PlainWorkshop/MiRemote](https://github.com/PlainWorkshop/MiRemote) | macOS，Swift | ATVV + IMA ADPCM；自带基于 BlackHole v0.5.0 的 HAL 驱动"MiRemote"（GPL-3.0，源码 `Driver/MiRemote-driver-source.tar.gz`），脚本 `scripts/build-driver.sh`、`install-driver.sh`、`uninstall-driver.sh`；用 `hidutil` 屏蔽原按键 | 自写虚拟麦克风驱动的做法参考，最后改用现成 BlackHole 2ch |
| [jinsihou19/codex-wand](https://github.com/jinsihou19/codex-wand) | macOS，Swift | CoreBluetooth 走 ATVV，自带 "CodexWand BlackHole 2ch" 驱动，IOHIDManager 读按键。`device-profiles/xiaomi-arn9.json` 的 PID 也是 `0x32B8`，但走 ATVV | 不适用于本机（无 AB5E 服务） |
| [Lucasmantou/MiControl](https://github.com/Lucasmantou/MiControl) | Windows，Rust/Tauri | RC001/RC003 的 ATVV；记录需要 MIC_EXTEND `0x0E`，否则约 5–6 秒后停止推流；RC001 的样例数据是模拟的 | 提示测试长按语音；本机实测 12 秒不中断 |
| [fanxeon/mi-ao](https://github.com/fanxeon/mi-ao) | macOS | ATVV，验证过小米蓝牙遥控器 2 Pro 固件 2671；在系统蓝牙设置中同时长按菜单键和主页键配对 | 本机试过，Mac 仍不发起配对 |
| [xxb26553663-star/remote-bridge-hub](https://github.com/xxb26553663-star/remote-bridge-hub) | Windows | RC003 的 ATVV：GET_CAPS `0A 01 00 00 03 03`、MIC_OPEN `0C 00`，见 `source/bridges/xiaomi/atvv_record.py` | 不适用于本机 |
| [dikeckaan/xiaomi-rc-bridge](https://github.com/dikeckaan/xiaomi-rc-bridge) | — | Realtek 系列，用 Report ID 5 请求语音，作者的麦克风没调通 | 无 |
| [HD838A/remote-mic-app](https://github.com/HD838A/remote-mic-app) | macOS | RC003，ATVV | 不适用于本机 |

本项目用到的库和工具：[egoist/mygo](https://github.com/egoist/mygo)（`v1.0.0-beta.11`，菜单栏和设置窗口；它的 `ffi` 包基于 purego）、[ebitengine/purego](https://github.com/ebitengine/purego)（`v0.11.1`，不用 cgo 调 FFmpeg、Core Audio、CGEvent）、[BlackHole](https://github.com/ExistentialAudio/BlackHole)（虚拟声卡，GPL-3.0）、Homebrew 的 FFmpeg（libavcodec 63，mSBC 解码）。

## 下一步

### 待验证

- Android 熄屏后连接能保持，还需实测按键和语音转发。
- DeepSeek 模式唤醒 Siri 后，验证等待 1 秒再提交文字是否足够。
- [ESP32 蓝牙中继](esp32-relay.md#待验证)的芯片和音频对照测试。ESP32-C3 已通过编译，暂缓真机验证。

### 已知问题

- [MiRC HFP](esp32-relay.md#键盘和麦克风共用经典蓝牙连接) 双模并发时偶有短暂断音，录音优先可选 ESP32-S3 搭配 MiRC Receiver。
- [系统语音输入](#系统语音输入的组字长句修正和断线测试)在拼音组字时会丢字，暂不修复。先选字或取消组字，等候选框关闭后再按语音键。
- [ESP32-S3 重启](esp32-relay.md#菜单切换与实际输入)时，未松开的按键可能短时连发，重连初期可能丢失按键。

### 可选改进

- 正常停止中继前主动关闭遥控器麦克风。
- 用 mDNS 自动发现 Mac 地址，免去手动填写 IP。
