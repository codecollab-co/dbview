package dbview.bridge;

import java.io.BufferedInputStream;
import java.io.BufferedOutputStream;
import java.io.DataInputStream;
import java.io.EOFException;
import java.io.FileDescriptor;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.util.Map;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/**
 * DBView JDBC bridge. Speaks framed JSON-RPC on stdin and stdout: a 4-byte big-endian
 * length, then UTF-8 JSON. Logs go to stderr only. The process ends when stdin closes,
 * so it never outlives its parent.
 */
public final class Main {
    static final int PROTOCOL = 1;
    static final String BUILD = "0.1.0";
    private static final int MAX_FRAME = 64 << 20;

    private static OutputStream out;

    /** Writes one frame. Responses come from many threads, so writes are serialised. */
    static synchronized void send(StringBuilder json) throws IOException {
        byte[] b = json.toString().getBytes(StandardCharsets.UTF_8);
        out.write(new byte[] {(byte) (b.length >>> 24), (byte) (b.length >>> 16), (byte) (b.length >>> 8), (byte) b.length});
        out.write(b);
        out.flush();
    }

    public static void main(String[] args) throws Exception {
        out = new BufferedOutputStream(new FileOutputStream(FileDescriptor.out), 1 << 16);
        System.setOut(System.err); // a driver that prints must not corrupt the protocol stream
        DataInputStream in = new DataInputStream(new BufferedInputStream(System.in, 1 << 16));
        Handlers h = new Handlers();
        ExecutorService pool = Executors.newCachedThreadPool(r -> {
            Thread t = new Thread(r, "bridge-worker");
            t.setDaemon(true);
            return t;
        });
        while (true) {
            int len;
            try {
                len = in.readInt();
            } catch (EOFException e) {
                break; // the parent is gone or asked us to stop
            }
            if (len < 0 || len > MAX_FRAME) {
                System.err.println("bad frame length " + len);
                break;
            }
            byte[] buf = new byte[len];
            in.readFully(buf);
            Object id = null;
            try {
                @SuppressWarnings("unchecked")
                Map<String, Object> req = (Map<String, Object>) Json.parse(new String(buf, StandardCharsets.UTF_8));
                id = req.get("id");
                String method = (String) req.get("method");
                @SuppressWarnings("unchecked")
                Map<String, Object> params = req.get("params") == null ? Map.of() : (Map<String, Object>) req.get("params");
                if ("shutdown".equals(method)) {
                    reply(id, new StringBuilder("{}"));
                    break;
                }
                h.prepare(method, params); // cheap bookkeeping that must happen in arrival order
                final Object rid = id;
                pool.execute(() -> h.run(rid, method, params));
            } catch (Exception e) {
                Handlers.fail(id, e, false);
            }
        }
        h.closeAll();
        Runtime.getRuntime().halt(0);
    }

    static void reply(Object id, StringBuilder result) throws IOException {
        StringBuilder b = new StringBuilder(result.length() + 32);
        b.append("{\"id\":").append(id).append(",\"result\":").append(result).append('}');
        send(b);
    }
}
