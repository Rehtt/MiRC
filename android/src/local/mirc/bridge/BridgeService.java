package local.mirc.bridge;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.bluetooth.BluetoothAdapter;
import android.bluetooth.BluetoothDevice;
import android.bluetooth.BluetoothGatt;
import android.bluetooth.BluetoothGattCallback;
import android.bluetooth.BluetoothGattCharacteristic;
import android.bluetooth.BluetoothGattDescriptor;
import android.bluetooth.BluetoothGattService;
import android.bluetooth.BluetoothProfile;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.net.wifi.WifiManager;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.PowerManager;
import android.os.SystemClock;
import android.util.Log;

import java.util.ArrayDeque;
import java.util.UUID;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;

/**
 * Foreground service that keeps the relay running with the screen off: it holds the
 * remote's GATT connection, a partial wake lock and a Wi-Fi lock, and forwards key
 * reports (0x0034), the voice key state (0x0042) and mSBC voice (0x0046/4A/4E) to the Mac.
 * It opens the remote's mic while the voice key is held, with the command from the
 * Xiaomi TV Bluetooth.apk: 20 bytes to Report ID 4 (0x003F), 00 00 00 80 01 opens, … 00 closes.
 */
public class BridgeService extends Service {
    static final String ACTION_STOP = "local.mirc.bridge.STOP";
    private static final String TAG = "MiRC";
    private static final String CHANNEL = "relay";
    private static final int NOTIFICATION = 1;
    private static final UUID HID_SERVICE = UUID.fromString("00001812-0000-1000-8000-00805f9b34fb");
    private static final UUID CCCD = UUID.fromString("00002902-0000-1000-8000-00805f9b34fb");
    private static final int KEY_HANDLE = 0x0034;
    private static final int MIC_SWITCH_HANDLE = 0x003F;
    private static final int VOICE_CONTROL_HANDLE = 0x0042;
    private static final int MIC_RETRIES = 3;

    /** What the activity shows; called on any thread. */
    interface Listener {
        void onLog(String line);

        void onStatus();
    }

    private static volatile BridgeService instance;
    private static volatile Listener listener;
    private static final StringBuilder history = new StringBuilder();

    static BridgeService get() {
        return instance;
    }

    static void setListener(Listener l) {
        listener = l;
    }

    static synchronized String history() {
        return history.toString();
    }

    private final Handler main = new Handler(Looper.getMainLooper());
    private long startedAt;
    private SharedPreferences prefs;
    private Relay relay;
    private PowerManager.WakeLock wakeLock;
    private WifiManager.WifiLock wifiLock;

    private BluetoothGatt gatt;
    private final ArrayDeque<BluetoothGattDescriptor> pending = new ArrayDeque<>();
    private boolean discovering;
    private BluetoothGattCharacteristic micSwitch;
    // Mic state, guarded by this.
    private boolean micOpen;
    private boolean micWanted;
    private boolean ready;
    private boolean writing;
    private int micFailures;
    private volatile CountDownLatch closing;
    private int audioFrames;
    private boolean voiceKeyHeld;
    private volatile boolean bleConnected;

    boolean isRemoteConnected() {
        return bleConnected;
    }

    boolean isMacConnected() {
        return relay != null && relay.isConnected();
    }

    void configure(String host, String token) {
        prefs.edit().putString("host", host).putString("token", token).apply();
        relay.configure(host, token);
        log("已保存，连接 " + host);
    }

    @Override
    public void onCreate() {
        super.onCreate();
        startedAt = SystemClock.elapsedRealtime();
        prefs = getSharedPreferences("relay", MODE_PRIVATE);
        instance = this;

        NotificationManager nm = getSystemService(NotificationManager.class);
        nm.createNotificationChannel(new NotificationChannel(CHANNEL, "转发状态", NotificationManager.IMPORTANCE_LOW));
        startForeground(NOTIFICATION, notification());

        // CPU stays on for the TCP thread; the Wi-Fi lock keeps the radio out of power save,
        // which otherwise holds packets for hundreds of ms with the screen off.
        wakeLock = getSystemService(PowerManager.class).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "mirc:relay");
        wakeLock.acquire();
        wifiLock = ((WifiManager) getApplicationContext().getSystemService(Context.WIFI_SERVICE))
                .createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "mirc:relay");
        wifiLock.acquire();

        relay = new Relay(new Relay.Listener() {
            @Override
            public void onState(String text) {
                log(text);
                statusChanged();
            }
        });
        relay.configure(prefs.getString("host", ""), prefs.getString("token", ""));
        relay.start();
        connectRemote();
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent != null && ACTION_STOP.equals(intent.getAction())) {
            log("停止转发");
            stopSelf();
            return START_NOT_STICKY;
        }
        return START_STICKY;
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    @Override
    public void onDestroy() {
        if (gatt != null) {
            // Leave the remote with its mic closed, waiting briefly for the write to land.
            final CountDownLatch done = new CountDownLatch(1);
            boolean sent = false;
            synchronized (this) {
                if (micOpen && micSwitch != null && !writing) {
                    closing = done;
                    micSwitch.setValue(micPacket(false));
                    sent = gatt.writeCharacteristic(micSwitch);
                }
            }
            if (sent) {
                try {
                    done.await(500, TimeUnit.MILLISECONDS);
                } catch (InterruptedException ignored) {
                }
            }
            gatt.close();
            gatt = null;
        }
        relay.stop();
        if (wifiLock.isHeld()) wifiLock.release();
        if (wakeLock.isHeld()) wakeLock.release();
        instance = null;
        bleConnected = false;
        statusChanged();
        super.onDestroy();
    }

    private Notification notification() {
        PendingIntent open = PendingIntent.getActivity(this, 0, new Intent(this, MainActivity.class), 0);
        PendingIntent stop = PendingIntent.getService(this, 1,
                new Intent(this, BridgeService.class).setAction(ACTION_STOP), 0);
        String text = "遥控器" + (bleConnected ? "已连接" : "未连接")
                + "，Mac" + (isMacConnected() ? "已连接" : "未连接");
        return new Notification.Builder(this, CHANNEL)
                .setSmallIcon(android.R.drawable.stat_sys_data_bluetooth)
                .setContentTitle("遥控器转发中")
                .setContentText(text)
                .setContentIntent(open)
                .setOngoing(true)
                .addAction(new Notification.Action.Builder(null, "停止", stop).build())
                .build();
    }

    private void statusChanged() {
        main.post(new Runnable() {
            @Override
            public void run() {
                if (instance != null) {
                    getSystemService(NotificationManager.class).notify(NOTIFICATION, notification());
                }
                Listener l = listener;
                if (l != null) l.onStatus();
            }
        });
    }

    private void connectRemote() {
        if (checkSelfPermission("android.permission.BLUETOOTH_PRIVILEGED")
                != android.content.pm.PackageManager.PERMISSION_GRANTED) {
            log("没有 BLUETOOTH_PRIVILEGED 权限，收不到遥控器的 HID 通知。请用 Magisk 模块安装为系统应用。");
            return;
        }
        BluetoothAdapter adapter = BluetoothAdapter.getDefaultAdapter();
        if (adapter == null || !adapter.isEnabled()) {
            log("蓝牙未开启。");
            return;
        }
        BluetoothDevice remote = findRemote(adapter);
        if (remote == null) {
            log("没有找到已配对的小米遥控器。请先在系统蓝牙设置中配对。");
            return;
        }
        log("连接遥控器…（按任意键唤醒）");
        // autoConnect waits for the remote to wake up instead of timing out after 30 s.
        gatt = remote.connectGatt(this, true, callback, BluetoothDevice.TRANSPORT_LE);
    }

    /** Picks the bonded remote by name, preferring the one used last time. */
    private BluetoothDevice findRemote(BluetoothAdapter adapter) {
        String last = prefs.getString("remote", "");
        BluetoothDevice found = null;
        int count = 0;
        for (BluetoothDevice d : adapter.getBondedDevices()) {
            String name = d.getName();
            if (name == null || !(name.contains("遥控器") || name.contains("Xiaomi RC") || name.contains("Mi RC"))) continue;
            count++;
            if (found == null || d.getAddress().equals(last)) found = d;
        }
        if (found == null) return null;
        if (count > 1) log("找到 " + count + " 个遥控器，使用 " + found.getName() + "（" + found.getAddress() + "）。");
        prefs.edit().putString("remote", found.getAddress()).apply();
        return found;
    }

    private static byte[] micPacket(boolean open) {
        byte[] pkt = new byte[20];
        pkt[3] = (byte) 0x80;
        pkt[4] = (byte) (open ? 1 : 0);
        return pkt;
    }

    private final BluetoothGattCallback callback = new BluetoothGattCallback() {
        @Override
        public void onConnectionStateChange(BluetoothGatt g, int status, int newState) {
            if (newState == BluetoothProfile.STATE_CONNECTED) {
                log("遥控器已连接");
                // A 60-byte voice report needs ATT MTU >= 63.
                if (!g.requestMtu(247)) g.discoverServices();
            } else if (newState == BluetoothProfile.STATE_DISCONNECTED) {
                synchronized (BridgeService.this) {
                    pending.clear();
                    discovering = false;
                    ready = false;
                    writing = false;
                    micOpen = false;
                    micWanted = false;
                }
                bleConnected = false;
                // Tell the Mac nothing is held any more.
                relay.send(Relay.KEY, new byte[8]);
                relay.send(Relay.VOICE, new byte[] {0});
                log("遥控器断开 status=" + status + "，等待重新连接");
                statusChanged();
                if (instance != null) g.connect();
            }
        }

        @Override
        public void onMtuChanged(BluetoothGatt g, int mtu, int status) {
            // Some stacks report MTU twice; discover only once per connection.
            if (!discovering) {
                discovering = true;
                g.discoverServices();
            }
        }

        @Override
        public void onServicesDiscovered(BluetoothGatt g, int status) {
            for (BluetoothGattService service : g.getServices()) {
                if (!service.getUuid().equals(HID_SERVICE)) continue;
                for (BluetoothGattCharacteristic item : service.getCharacteristics()) {
                    if (item.getInstanceId() == MIC_SWITCH_HANDLE) micSwitch = item;
                    BluetoothGattDescriptor cccd = item.getDescriptor(CCCD);
                    if ((item.getProperties() & BluetoothGattCharacteristic.PROPERTY_NOTIFY) != 0 && cccd != null) {
                        g.setCharacteristicNotification(item, true);
                        cccd.setValue(BluetoothGattDescriptor.ENABLE_NOTIFICATION_VALUE);
                        pending.add(cccd);
                    }
                }
            }
            log("订阅 " + pending.size() + " 个 HID 通知，开麦特征" + (micSwitch == null ? "未找到" : "已找到"));
            // Let a late duplicate MTU callback settle first; a request issued during it is dropped.
            final BluetoothGatt target = g;
            main.postDelayed(new Runnable() {
                @Override
                public void run() {
                    nextSubscription(target);
                }
            }, 500);
        }

        @Override
        public void onDescriptorWrite(BluetoothGatt g, BluetoothGattDescriptor d, int status) {
            if (status != 0) log(String.format("订阅 0x%04X 失败 status=%d", d.getCharacteristic().getInstanceId(), status));
            nextSubscription(g);
        }

        @Override
        public void onCharacteristicWrite(BluetoothGatt g, BluetoothGattCharacteristic item, int status) {
            if (item.getInstanceId() != MIC_SWITCH_HANDLE) return;
            CountDownLatch c = closing;
            if (c != null) {
                c.countDown();
                return;
            }
            synchronized (BridgeService.this) {
                writing = false;
                byte[] v = item.getValue();
                boolean open = v != null && v.length > 4 && v[4] == 1;
                if (status == 0) {
                    micOpen = open;
                    micFailures = 0;
                } else {
                    micFailures++;
                    log("开麦写入失败 status=" + status);
                }
                syncMic(g);
            }
        }

        @Override
        public void onCharacteristicChanged(BluetoothGatt g, BluetoothGattCharacteristic item) {
            byte[] value = item.getValue();
            int handle = item.getInstanceId();
            if (handle == KEY_HANDLE && value.length == 8) {
                relay.send(Relay.KEY, value);
                boolean voiceKey = value[2] == 0x3E;
                if (voiceKey != voiceKeyHeld) {
                    voiceKeyHeld = voiceKey;
                    log("语音键报告 " + (voiceKey ? "按下" : "松开") + "，已收音频 " + audioFrames + " 帧");
                }
            } else if (handle == VOICE_CONTROL_HANDLE && value.length == 20) {
                boolean on = value[0] == 1;
                relay.send(Relay.VOICE, new byte[] {(byte) (on ? 1 : 0)});
                log("控制报告 0x0042 " + (on ? "开始" : "结束"));
                if (on) {
                    audioFrames = 0;
                } else {
                    log("语音结束，收到 " + audioFrames + " 帧（" + audioFrames * 75 / 10 + " ms）");
                }
                synchronized (BridgeService.this) {
                    micWanted = on;
                    micFailures = 0; // a new press gets fresh retries
                    syncMic(g);
                }
            } else if (value.length == 60 && (handle == 0x0046 || handle == 0x004A || handle == 0x004E)) {
                audioFrames++;
                relay.send(Relay.AUDIO, value);
            }
        }
    };

    private void nextSubscription(BluetoothGatt g) {
        BluetoothGattDescriptor next;
        synchronized (this) {
            next = pending.poll();
            if (next == null) {
                // Voice frames arrive every 7.5 ms; ask for the shortest connection interval.
                g.requestConnectionPriority(BluetoothGatt.CONNECTION_PRIORITY_HIGH);
                ready = true;
                bleConnected = true;
                log("遥控器就绪");
                statusChanged();
                return;
            }
        }
        if (!g.writeDescriptor(next)) {
            log("订阅请求未发出 " + next.getCharacteristic().getUuid());
            nextSubscription(g);
        }
    }

    // One mic write in flight at a time, only after setup; give up after a few failures.
    private void syncMic(BluetoothGatt g) {
        if (!ready || writing || micSwitch == null || micWanted == micOpen) return;
        if (micFailures >= MIC_RETRIES) {
            log("开麦写入连续失败 " + micFailures + " 次，等下次按语音键再试");
            return;
        }
        micSwitch.setValue(micPacket(micWanted));
        micSwitch.setWriteType(BluetoothGattCharacteristic.WRITE_TYPE_DEFAULT);
        writing = g.writeCharacteristic(micSwitch);
        if (!writing) {
            micFailures++;
            log("开麦写入请求未发出");
        }
    }

    void log(String message) {
        String line = String.format("[%.1f] %s", (SystemClock.elapsedRealtime() - startedAt) / 1000.0, message);
        Log.i(TAG, line);
        synchronized (BridgeService.class) {
            history.insert(0, line + "\n");
            if (history.length() > 20000) history.setLength(20000);
        }
        Listener l = listener;
        if (l != null) l.onLog(line);
    }
}
