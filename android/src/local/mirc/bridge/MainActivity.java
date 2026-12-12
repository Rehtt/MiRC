package local.mirc.bridge;

import android.app.Activity;
import android.content.Intent;
import android.content.SharedPreferences;
import android.os.Bundle;
import android.text.InputType;
import android.view.InputDevice;
import android.view.KeyEvent;
import android.view.View;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

/**
 * Settings and log for the relay. The relay itself runs in BridgeService, which keeps
 * forwarding with the screen off or this screen closed.
 *
 * Settings: type the Mac's address and token below, or
 *   adb shell am start -n local.mirc.bridge/.MainActivity --es host 192.168.1.5 --es token abcd
 */
public class MainActivity extends Activity implements BridgeService.Listener {
    private static final int REMOTE_VENDOR = 0x2717;

    private TextView logView;
    private TextView statusView;
    private SharedPreferences prefs;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        prefs = getSharedPreferences("relay", MODE_PRIVATE);
        String host = getIntent().getStringExtra("host");
        String token = getIntent().getStringExtra("token");
        if (host != null && token != null) {
            prefs.edit().putString("host", host.trim()).putString("token", token.trim()).apply();
            BridgeService s = BridgeService.get();
            if (s != null) s.configure(host.trim(), token.trim());
        }
        buildUi();
        startForegroundService(new Intent(this, BridgeService.class));
    }

    @Override
    protected void onResume() {
        super.onResume();
        BridgeService.setListener(this);
        logView.setText(BridgeService.history());
        onStatus();
    }

    @Override
    protected void onPause() {
        BridgeService.setListener(null);
        super.onPause();
    }

    private void buildUi() {
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setPadding(24, 24, 24, 24);

        final EditText host = new EditText(this);
        host.setHint("Mac 地址，如 192.168.1.5");
        host.setSingleLine(true);
        host.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        host.setText(prefs.getString("host", ""));
        final EditText token = new EditText(this);
        token.setHint("令牌（Mac 菜单栏里点击复制）");
        token.setSingleLine(true);
        token.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        token.setText(prefs.getString("token", ""));

        Button save = new Button(this);
        save.setText("保存并连接");
        save.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                String h = host.getText().toString().trim(), t = token.getText().toString().trim();
                prefs.edit().putString("host", h).putString("token", t).apply();
                BridgeService s = BridgeService.get();
                if (s != null) {
                    s.configure(h, t);
                } else {
                    startForegroundService(new Intent(MainActivity.this, BridgeService.class));
                }
            }
        });
        Button stop = new Button(this);
        stop.setText("停止转发");
        stop.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                stopService(new Intent(MainActivity.this, BridgeService.class));
                onStatus();
            }
        });
        Button start = new Button(this);
        start.setText("开始转发");
        start.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                startForegroundService(new Intent(MainActivity.this, BridgeService.class));
            }
        });
        LinearLayout buttons = new LinearLayout(this);
        buttons.addView(save);
        buttons.addView(start);
        buttons.addView(stop);

        statusView = new TextView(this);
        statusView.setTextSize(14);
        logView = new TextView(this);
        logView.setTextSize(11);
        ScrollView scroll = new ScrollView(this);
        scroll.addView(logView);

        root.addView(host);
        root.addView(token);
        root.addView(buttons);
        root.addView(statusView);
        root.addView(scroll, new LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, 0, 1));
        setContentView(root);
    }

    @Override
    public void onLog(final String line) {
        runOnUiThread(new Runnable() {
            @Override
            public void run() {
                logView.setText(BridgeService.history());
            }
        });
    }

    @Override
    public void onStatus() {
        runOnUiThread(new Runnable() {
            @Override
            public void run() {
                BridgeService s = BridgeService.get();
                if (s == null) {
                    statusView.setText("转发已停止");
                    return;
                }
                statusView.setText("遥控器：" + (s.isRemoteConnected() ? "已连接" : "未连接")
                        + "    Mac：" + (s.isMacConnected() ? "已连接" : "未连接"));
            }
        });
    }

    @Override
    public boolean dispatchKeyEvent(KeyEvent event) {
        InputDevice device = event.getDevice();
        // The service reads the remote's raw reports over GATT; swallow the copies Android
        // makes of them while this screen is open, so Back/Volume do not act on the phone.
        if (device != null && device.getVendorId() == REMOTE_VENDOR) return true;
        return super.dispatchKeyEvent(event);
    }
}
