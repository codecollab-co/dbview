package dbview.bridge;

import java.io.File;
import java.io.IOException;
import java.math.BigDecimal;
import java.net.URL;
import java.net.URLClassLoader;
import java.sql.Connection;
import java.sql.DatabaseMetaData;
import java.sql.Driver;
import java.sql.ResultSet;
import java.sql.ResultSetMetaData;
import java.sql.SQLException;
import java.sql.Statement;
import java.sql.Types;
import java.util.ArrayList;
import java.util.Base64;
import java.util.List;
import java.util.Map;
import java.util.Properties;
import java.util.ServiceLoader;
import java.util.concurrent.ConcurrentHashMap;

/** The JSON-RPC methods. Handles are chosen by the caller so a cancel can name a statement that has not started yet. */
final class Handlers {
    /** A batch ends at this many rows or about this many bytes of JSON, whichever comes first. */
    private static final int BATCH_BYTES = 1 << 20;
    private static final int MAX_CELL = 64 * 1024;

    private static final class Conn {
        volatile Connection c;
        volatile boolean closed;
    }

    private static final class Stmt {
        final String conn;
        volatile Statement st;
        volatile boolean cancelled;
        ResultSet rs;
        int[] kinds;
        Stmt(String conn) { this.conn = conn; }
    }

    private static final class Loaded {
        final List<Driver> drivers = new ArrayList<>();
    }

    private final Map<String, Loaded> drivers = new ConcurrentHashMap<>();
    private final Map<String, Conn> conns = new ConcurrentHashMap<>();
    private final Map<String, Stmt> stmts = new ConcurrentHashMap<>();

    /** An exception that carries a protocol error kind. */
    private static final class Failure extends Exception {
        private static final long serialVersionUID = 1L;
        final String kind;
        Failure(String kind, String message) { super(message); this.kind = kind; }
    }

    void prepare(String method, Map<String, Object> p) {
        switch (method) {
            case "conn.open": conns.put(str(p, "conn"), new Conn()); break;
            case "conn.close": { Conn c = conns.get(str(p, "conn")); if (c != null) c.closed = true; break; }
            case "stmt.execute": stmts.put(str(p, "stmt"), new Stmt(str(p, "conn"))); break;
            case "stmt.cancel": { Stmt s = stmts.get(str(p, "stmt")); if (s != null) s.cancelled = true; break; }
            default: break;
        }
    }

    void run(Object id, String method, Map<String, Object> p) {
        try {
            Main.reply(id, dispatch(method, p));
        } catch (Throwable t) {
            fail(id, t, false);
        }
    }

    /** A failure of a statement that the caller cancelled is reported as a cancel, whatever the driver says. */
    private static Exception cancelled(Stmt s, Throwable t) {
        if (t instanceof Error) throw (Error) t;
        return s != null && s.cancelled && t instanceof SQLException ? new Failure("cancelled", "the statement was cancelled") : (Exception) t;
    }

    static void fail(Object id, Throwable t, boolean cancelled) {
        StringBuilder b = new StringBuilder("{\"id\":").append(id).append(",\"error\":{");
        String kind = cancelled ? "cancelled" : "internal";
        String state = null;
        int vendor = 0;
        if (t instanceof Failure) kind = ((Failure) t).kind;
        else if (t instanceof IllegalArgumentException) kind = "bad_request";
        else if (t instanceof SQLException && !cancelled) {
            kind = "sql";
            for (Throwable c = t; c != null; c = c.getCause()) {
                if (c instanceof SQLException && ((SQLException) c).getSQLState() != null) {
                    state = ((SQLException) c).getSQLState();
                    vendor = ((SQLException) c).getErrorCode();
                    break;
                }
            }
            if (state == null) vendor = ((SQLException) t).getErrorCode();
        }
        String msg = t.getMessage() == null ? t.getClass().getName() : t.getMessage();
        b.append("\"kind\":\"").append(kind).append("\",\"message\":");
        Json.quote(b, msg);
        if (state != null) { b.append(",\"sqlState\":"); Json.quote(b, state); }
        b.append(",\"vendorCode\":").append(vendor).append(",\"class\":");
        Json.quote(b, t.getClass().getName());
        b.append("}}");
        try { Main.send(b); } catch (IOException e) { System.err.println("cannot send: " + e); }
    }

    private StringBuilder dispatch(String method, Map<String, Object> p) throws Exception {
        switch (method) {
            case "hello": return hello();
            case "drivers.load": return loadDrivers(p);
            case "conn.open": return open(p);
            case "conn.close": closeConn(str(p, "conn")); return new StringBuilder("{}");
            case "conn.ping": return ping(p);
            case "conn.tx": return tx(p);
            case "stmt.execute": return execute(p);
            case "stmt.fetch": return fetch(p);
            case "stmt.cancel": return cancel(p);
            case "stmt.close": closeStmt(str(p, "stmt"), Boolean.TRUE.equals(p.get("cancel"))); return new StringBuilder("{}");
            default:
                if (method.startsWith("meta.")) return meta(method.substring(5), p);
                throw new IllegalArgumentException("unknown method " + method);
        }
    }

    // ---- helpers

    private static String str(Map<String, Object> p, String k) {
        Object v = p.get(k);
        if (v == null) throw new IllegalArgumentException("missing " + k);
        return v.toString();
    }

    private static String optStr(Map<String, Object> p, String k) {
        Object v = p.get(k);
        return v == null ? null : v.toString();
    }

    private static int intOr(Map<String, Object> p, String k, int d) {
        Object v = p.get(k);
        return v instanceof Number ? ((Number) v).intValue() : d;
    }

    private static StringBuilder obj(String k, String v) {
        StringBuilder b = new StringBuilder("{\"").append(k).append("\":");
        Json.quote(b, v);
        return b.append('}');
    }

    private Connection conn(Map<String, Object> p) throws Failure {
        Conn c = conns.get(str(p, "conn"));
        if (c == null || c.c == null || c.closed) throw new Failure("closed", "the connection is closed");
        return c.c;
    }

    // ---- methods

    private StringBuilder hello() {
        StringBuilder b = new StringBuilder("{\"protocol\":").append(Main.PROTOCOL).append(",\"build\":");
        Json.quote(b, Main.BUILD);
        b.append(",\"java\":");
        Json.quote(b, System.getProperty("java.version"));
        b.append(",\"vm\":");
        Json.quote(b, System.getProperty("java.vm.name"));
        b.append(",\"maxMemory\":").append(Runtime.getRuntime().maxMemory()).append('}');
        return b;
    }

    @SuppressWarnings("unchecked")
    private StringBuilder loadDrivers(Map<String, Object> p) throws Exception {
        String id = str(p, "id");
        List<URL> urls = new ArrayList<>();
        for (Object o : (List<Object>) p.get("jars")) {
            File f = new File(o.toString());
            if (!f.isFile()) throw new Failure("driver", "driver file not found: " + f);
            urls.add(f.toURI().toURL());
        }
        Loaded l = new Loaded();
        // One class loader per driver id, so two drivers with clashing libraries can coexist.
        URLClassLoader loader = new URLClassLoader(urls.toArray(new URL[0]), ClassLoader.getPlatformClassLoader());
        for (Driver d : ServiceLoader.load(Driver.class, loader)) l.drivers.add(d);
        if (l.drivers.isEmpty()) throw new Failure("driver", "no JDBC driver found in the given files");
        drivers.put(id, l);
        StringBuilder b = new StringBuilder("{\"drivers\":[");
        for (int i = 0; i < l.drivers.size(); i++) {
            if (i > 0) b.append(',');
            Json.quote(b, l.drivers.get(i).getClass().getName());
        }
        return b.append("]}");
    }

    @SuppressWarnings("unchecked")
    private StringBuilder open(Map<String, Object> p) throws Exception {
        String key = str(p, "conn");
        Conn slot = conns.get(key);
        try {
            Loaded l = drivers.get(str(p, "driver"));
            if (l == null) throw new Failure("driver", "driver " + p.get("driver") + " is not loaded");
            String url = str(p, "url");
            Driver d = null;
            for (Driver c : l.drivers) if (c.acceptsURL(url)) { d = c; break; }
            if (d == null) throw new Failure("driver", "no loaded driver accepts this URL");
            Properties props = new Properties();
            Map<String, Object> given = (Map<String, Object>) p.get("props");
            if (given != null) for (Map.Entry<String, Object> e : given.entrySet()) props.setProperty(e.getKey(), String.valueOf(e.getValue()));
            if (p.get("user") != null) props.setProperty("user", str(p, "user"));
            if (p.get("password") != null) props.setProperty("password", str(p, "password"));
            Connection c = d.connect(url, props);
            if (c == null) throw new Failure("driver", "the driver did not accept the URL");
            if (slot.closed) { c.close(); throw new Failure("cancelled", "cancelled while connecting"); }
            if (optStr(p, "schema") != null) c.setSchema(str(p, "schema"));
            if (Boolean.TRUE.equals(p.get("readOnly"))) c.setReadOnly(true);
            slot.c = c;
            DatabaseMetaData m = c.getMetaData();
            StringBuilder b = new StringBuilder("{\"product\":");
            Json.quote(b, m.getDatabaseProductName());
            b.append(",\"version\":");
            Json.quote(b, m.getDatabaseProductVersion());
            b.append(",\"catalog\":");
            Json.quote(b, c.getCatalog() == null ? "" : c.getCatalog());
            b.append(",\"schema\":");
            Json.quote(b, c.getSchema() == null ? "" : c.getSchema());
            b.append(",\"escape\":");
            Json.quote(b, m.getSearchStringEscape() == null ? "" : m.getSearchStringEscape());
            return b.append('}');
        } catch (Throwable t) {
            conns.remove(key);
            throw t;
        }
    }

    private void closeConn(String id) {
        Conn c = conns.remove(id);
        if (c == null) return;
        c.closed = true;
        stmts.values().removeIf(s -> id.equals(s.conn));
        if (c.c != null) {
            try { c.c.close(); } catch (Exception e) { System.err.println("close: " + e); }
        }
    }

    private StringBuilder ping(Map<String, Object> p) throws Exception {
        if (!conn(p).isValid(intOr(p, "timeoutSec", 5))) throw new SQLException("the connection is not valid", "08003");
        return new StringBuilder("{}");
    }

    private StringBuilder tx(Map<String, Object> p) throws Exception {
        Connection c = conn(p);
        switch (str(p, "op")) {
            case "begin": c.setAutoCommit(false); break;
            case "commit": try { c.commit(); } finally { c.setAutoCommit(true); } break;
            case "rollback": try { c.rollback(); } finally { c.setAutoCommit(true); } break;
            default: throw new IllegalArgumentException("unknown op");
        }
        return new StringBuilder("{}");
    }

    private StringBuilder cancel(Map<String, Object> p) {
        Stmt s = stmts.get(str(p, "stmt"));
        if (s != null && s.st != null) {
            try { s.st.cancel(); } catch (Exception e) { System.err.println("cancel: " + e); }
        }
        return new StringBuilder("{}");
    }

    private void closeStmt(String id, boolean cancelFirst) {
        Stmt s = stmts.remove(id);
        if (s == null || s.st == null) return;
        try {
            // For drivers that need it (SQL Server): closing a statement with unread rows would otherwise wait for the server to send them all.
            // Not the default, because H2 keeps a cancel pending and applies it to the next statement of the session.
            if (cancelFirst) s.st.cancel();
        } catch (Exception e) { /* nothing running */ }
        try { s.st.close(); } catch (Exception e) { System.err.println("close statement: " + e); }
    }

    private StringBuilder execute(Map<String, Object> p) throws Exception {
        String id = str(p, "stmt");
        Stmt s = stmts.get(id);
        try {
            Connection c = conn(p);
            Statement st = c.createStatement();
            s.st = st;
            if (s.cancelled) throw new SQLException("cancelled", "HY008");
            st.setFetchSize(intOr(p, "fetchSize", 500));
            boolean hasRs = st.execute(str(p, "sql"));
            long affected = -1;
            while (!hasRs) {
                long n = st.getLargeUpdateCount();
                if (n == -1) break;
                affected = affected < 0 ? n : affected + n;
                hasRs = st.getMoreResults();
            }
            StringBuilder b = new StringBuilder("{\"columns\":[");
            if (!hasRs) {
                closeStmt(id, false);
                return b.append("],\"rows\":[],\"done\":true,\"updateCount\":").append(affected).append('}');
            }
            s.rs = st.getResultSet();
            ResultSetMetaData md = s.rs.getMetaData();
            int n = md.getColumnCount();
            s.kinds = new int[n];
            for (int i = 1; i <= n; i++) {
                s.kinds[i - 1] = kindOf(md.getColumnType(i), md.getColumnTypeName(i), md.getPrecision(i));
                if (i > 1) b.append(',');
                b.append("{\"name\":");
                Json.quote(b, md.getColumnLabel(i));
                b.append(",\"typeName\":");
                Json.quote(b, md.getColumnTypeName(i) == null ? "" : md.getColumnTypeName(i));
                b.append(",\"kind\":").append(s.kinds[i - 1] == K_REAL ? K_FLOAT : s.kinds[i - 1]).append('}');
            }
            b.append("],");
            rows(b, id, s, intOr(p, "max", 500));
            return b.append('}');
        } catch (Throwable t) {
            Exception e = cancelled(s, t);
            closeStmt(id, false);
            throw e;
        }
    }

    private StringBuilder fetch(Map<String, Object> p) throws Exception {
        String id = str(p, "stmt");
        Stmt s = stmts.get(id);
        if (s == null || s.rs == null) throw new Failure("closed", "the statement is closed");
        try {
            StringBuilder b = new StringBuilder("{");
            rows(b, id, s, intOr(p, "max", 500));
            return b.append('}');
        } catch (Throwable t) {
            Exception e = cancelled(s, t);
            closeStmt(id, false);
            throw e;
        }
    }

    /** Appends "rows":[...],"done":bool and frees the statement at the end of the result. */
    private void rows(StringBuilder b, String id, Stmt s, int max) throws Exception {
        b.append("\"rows\":[");
        int n = 0;
        boolean more = true;
        while (n < max && b.length() < BATCH_BYTES) {
            if (!s.rs.next()) { more = false; break; }
            if (n++ > 0) b.append(',');
            b.append('[');
            for (int i = 0; i < s.kinds.length; i++) {
                if (i > 0) b.append(',');
                cell(b, s.rs, i + 1, s.kinds[i]);
            }
            b.append(']');
        }
        b.append("],\"done\":").append(!more).append(",\"updateCount\":-1");
        if (!more) closeStmt(id, false);
    }

    // ---- cell encoding. The kinds are the numbers the Go side decodes.

    static final int K_REAL = 10; // float32: sent as K_FLOAT, read with getFloat so 0.1f stays 0.1
    static final int K_INT = 1, K_FLOAT = 2, K_DECIMAL = 3, K_BOOL = 4, K_TEXT = 5, K_BYTES = 6, K_TIME = 7, K_JSON = 8, K_OTHER = 9;

    static int kindOf(int type, String name, int precision) {
        switch (type) {
            case Types.TINYINT: case Types.SMALLINT: case Types.INTEGER: case Types.BIGINT: return K_INT;
            case Types.REAL: return K_REAL;
            case Types.FLOAT: case Types.DOUBLE: case 100: case 101: return K_FLOAT; // 100, 101: Oracle BINARY_FLOAT and BINARY_DOUBLE
            case Types.DECIMAL: case Types.NUMERIC: return K_DECIMAL;
            case Types.BOOLEAN: return K_BOOL;
            case Types.BIT: return precision > 1 ? K_OTHER : K_BOOL;
            case Types.CHAR: case Types.VARCHAR: case Types.LONGVARCHAR: case Types.NCHAR: case Types.NVARCHAR:
            case Types.LONGNVARCHAR: case Types.CLOB: case Types.NCLOB: case Types.SQLXML: return K_TEXT;
            case Types.BINARY: case Types.VARBINARY: case Types.LONGVARBINARY: case Types.BLOB: return K_BYTES;
            case Types.DATE: case Types.TIME: case Types.TIMESTAMP: case Types.TIME_WITH_TIMEZONE:
            case Types.TIMESTAMP_WITH_TIMEZONE: case -155: case -101: case -102: return K_TIME; // -155 SQL Server DATETIMEOFFSET, -101 and -102 Oracle zoned timestamps
            default:
                return name != null && name.toUpperCase().startsWith("JSON") ? K_JSON : K_OTHER;
        }
    }

    private static void cell(StringBuilder b, ResultSet rs, int i, int kind) throws SQLException {
        switch (kind) {
            case K_INT: {
                long v = rs.getLong(i);
                b.append(rs.wasNull() ? "null" : Long.toString(v));
                return;
            }
            case K_FLOAT: case K_REAL: {
                double v = kind == K_REAL ? rs.getFloat(i) : rs.getDouble(i);
                String t = kind == K_REAL ? Float.toString((float) v) : Double.toString(v);
                if (rs.wasNull()) b.append("null");
                else if (Double.isNaN(v) || Double.isInfinite(v)) b.append('"').append(t).append('"');
                else b.append(t);
                return;
            }
            case K_DECIMAL: {
                BigDecimal v = rs.getBigDecimal(i);
                if (v == null) { b.append("null"); return; }
                String t = v.toPlainString();
                // A whole number that fits in a long is an integer (Oracle NUMBER has no integer type).
                if (v.scale() <= 0 && t.length() <= 18) b.append(t);
                else b.append('"').append(t).append('"');
                return;
            }
            case K_BOOL: {
                boolean v = rs.getBoolean(i);
                b.append(rs.wasNull() ? "null" : Boolean.toString(v));
                return;
            }
            case K_BYTES: {
                byte[] v = rs.getBytes(i);
                if (v == null) { b.append("null"); return; }
                int keep = Math.min(v.length, MAX_CELL);
                String enc = Base64.getEncoder().encodeToString(keep == v.length ? v : java.util.Arrays.copyOf(v, keep));
                if (keep == v.length) b.append('"').append(enc).append('"');
                else b.append("{\"v\":\"").append(enc).append("\",\"n\":").append(v.length).append('}');
                return;
            }
            default: {
                String v;
                try {
                    v = rs.getString(i);
                } catch (SQLException e) {
                    v = "<" + e.getMessage() + ">"; // a type the driver cannot show as text
                }
                if (v == null) { b.append("null"); return; }
                if (v.length() <= MAX_CELL) Json.quote(b, v);
                else {
                    b.append("{\"v\":");
                    Json.quote(b, v.substring(0, MAX_CELL));
                    b.append(",\"n\":").append(v.length()).append('}');
                }
            }
        }
    }

    // ---- metadata: DatabaseMetaData result sets, returned as column names plus rows of strings

    @SuppressWarnings("unchecked")
    private StringBuilder meta(String what, Map<String, Object> p) throws Exception {
        Connection c = conn(p);
        DatabaseMetaData m = c.getMetaData();
        String catalog = optStr(p, "catalog"), schema = optStr(p, "schema"), table = optStr(p, "table");
        ResultSet rs;
        switch (what) {
            case "catalogs": rs = m.getCatalogs(); break;
            case "schemas": rs = m.getSchemas(); break; // the schemas of the connection's own database; getSchemas(catalog, null) returns none on SQL Server
            case "tables": {
                List<Object> t = (List<Object>) p.get("types");
                // "table" narrows the list to one name (its REMARKS is the table comment)
                rs = m.getTables(catalog, schema, table == null ? "%" : esc(m, table), t == null ? null : t.stream().map(Object::toString).toArray(String[]::new));
                break;
            }
            case "columns": rs = m.getColumns(catalog, schema, table == null ? "%" : esc(m, table), "%"); break; // without "table", every table
            case "fkeys": rs = m.getImportedKeys(catalog, schema, table); break;
            case "procedures": rs = m.getProcedures(catalog, schema, "%"); break;
            case "functions": rs = m.getFunctions(catalog, schema, "%"); break;
            case "keys": rs = m.getPrimaryKeys(catalog, schema, table); break;
            case "indexes": rs = m.getIndexInfo(catalog, schema, table, false, true); break;
            default: throw new IllegalArgumentException("unknown metadata call " + what);
        }
        try (ResultSet r = rs) {
            ResultSetMetaData md = r.getMetaData();
            int n = md.getColumnCount();
            StringBuilder b = new StringBuilder("{\"columns\":[");
            for (int i = 1; i <= n; i++) {
                if (i > 1) b.append(',');
                Json.quote(b, md.getColumnLabel(i));
            }
            b.append("],\"rows\":[");
            boolean first = true;
            while (r.next()) {
                if (!first) b.append(',');
                first = false;
                b.append('[');
                for (int i = 1; i <= n; i++) {
                    if (i > 1) b.append(',');
                    String v = r.getString(i);
                    if (v == null) b.append("null");
                    else Json.quote(b, v);
                }
                b.append(']');
            }
            return b.append("]}");
        }
    }

    /** Escapes the pattern characters of a table name for getColumns. */
    private static String esc(DatabaseMetaData m, String name) throws SQLException {
        String e = m.getSearchStringEscape();
        if (e == null || e.isEmpty() || name == null) return name;
        return name.replace(e, e + e).replace("_", e + "_").replace("%", e + "%");
    }

    void closeAll() {
        for (String id : new ArrayList<>(conns.keySet())) closeConn(id);
    }
}
