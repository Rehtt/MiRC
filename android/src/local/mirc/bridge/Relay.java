package local.mirc.bridge;

import java.io.BufferedOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeUnit;

/**
 * TCP link to the Mac receiver, on its own thread, reconnecting every 2 s.
 * Frames: [type u8][len u16 big-endian][payload]. A ping goes out after 1 s without
 * other traffic; the Mac drops the link after 5 s of silence.
 */
final class Relay {
    static final byte PING = 0, HELLO = 1, KEY = 2, AUDIO = 3, VOICE = 4;
    private static final int PORT = 47800;
    // About 2 s of voice; past that the link is too slow and old frames are useless.
    private static final int QUEUE_LIMIT = 300;

    interface Listener {
        void onState(String text);
    }

    private final Listener listener;
    private final LinkedBlockingQueue<byte[]> queue = new LinkedBlockingQueue<>(QUEUE_LIMIT);
    private volatile String host = "", token = "";
    private volatile boolean running, connected;
    private volatile Socket socket;
    private Thread thread;
    private int dropped;

    Relay(Listener listener) {
        this.listener = listener;
    }

    boolean isConnected() {
        return connected;
    }

    /** Changes the Mac's address and token; the current link is dropped and redialled. */
    void configure(String host, String token) {
        this.host = host;
        this.token = token;
        Socket s = socket;
        if (s != null) {
            try {
                s.close();
            } catch (IOException ignored) {
            }
        }
    }

    void start() {
        running = true;
        thread = new Thread(new Runnable() {
            @Override
            public void run() {
                loop();
            }
        }, "relay");
        thread.start();
    }

    void stop() {
        running = false;
        configure(host, token);
        if (thread != null) thread.interrupt();
    }

    /** Queues a frame; frames are dropped while the Mac is not connected. */
    void send(byte type, byte[] payload) {
        if (!connected) return;
        byte[] f = new byte[3 + payload.length];
        f[0] = type;
        f[1] = (byte) (payload.length >> 8);
        f[2] = (byte) payload.length;
        System.arraycopy(payload, 0, f, 3, payload.length);
        if (!queue.offer(f)) dropped++;
    }

    private void loop() {
        while (running) {
            String h = host, t = token;
            if (h.isEmpty() || t.isEmpty()) {
                sleep(1000);
                continue;
            }
            Socket s = new Socket();
            try {
                s.setTcpNoDelay(true);
                s.connect(new InetSocketAddress(h, PORT), 3000);
                socket = s;
                OutputStream out = new BufferedOutputStream(s.getOutputStream());
                byte[] hello = t.getBytes(StandardCharsets.UTF_8);
                out.write(new byte[] {HELLO, (byte) (hello.length >> 8), (byte) hello.length});
                out.write(hello);
                out.flush();
                queue.clear();
                connected = true;
                listener.onState("Mac 已连接 " + h);
                while (running && h.equals(host) && t.equals(token)) {
                    byte[] f = queue.poll(1, TimeUnit.SECONDS);
                    if (f == null) f = new byte[] {PING, 0, 0};
                    out.write(f);
                    // Send as soon as the queue is empty; audio comes every 7.5 ms.
                    if (queue.isEmpty()) out.flush();
                    if (dropped > 0) {
                        listener.onState("网络太慢，丢弃 " + dropped + " 帧");
                        dropped = 0;
                    }
                }
            } catch (IOException e) {
                if (running) listener.onState("Mac 连接失败：" + e.getMessage());
            } catch (InterruptedException e) {
                break;
            } finally {
                boolean was = connected;
                connected = false;
                socket = null;
                try {
                    s.close();
                } catch (IOException ignored) {
                }
                if (was && running) listener.onState("Mac 断开");
            }
            sleep(2000);
        }
    }

    private static void sleep(long ms) {
        try {
            Thread.sleep(ms);
        } catch (InterruptedException ignored) {
        }
    }
}
