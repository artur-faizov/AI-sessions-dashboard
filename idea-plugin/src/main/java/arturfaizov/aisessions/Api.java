package arturfaizov.aisessions;

import com.google.gson.Gson;
import com.google.gson.JsonElement;
import com.google.gson.JsonObject;
import com.google.gson.reflect.TypeToken;

import java.io.IOException;
import java.net.URI;
import java.net.URLEncoder;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/** Client of the dashboard server's JSON API (see src/api.md); blocking, call it off the EDT. */
final class Api {
    private static final Gson GSON = new Gson();
    private final HttpClient http = HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(3)).build();
    private final String base;

    Api(String base) {
        this.base = base;
    }

    String base() {
        return base;
    }

    // ---- payloads (field names are the JSON keys) ----

    static final class Sums {
        long in, out, reason, cr, cw;

        long total() {
            return in + out + reason + cr + cw;
        }
    }

    static final class Node {
        String id, title, dir, state, prov;
        Object parent, agent, model;
        long maxctx, in, out, reason, cr, cw, created, updated, dur;
        boolean active;
        List<Node> children = new ArrayList<>();
        Sums subtree;
        Map<String, Sums> bymodel;
        long[][] beats; // [sent, finished] ms of each AI call; finished 0 = in flight

        String model() {
            return model == null ? "" : String.valueOf(model);
        }

        String agent() {
            return agent == null ? "" : String.valueOf(agent);
        }

        String title() {
            return title == null || title.isBlank() ? id : title;
        }

        List<Node> kids() {
            return children == null ? List.of() : children;
        }
    }

    static final class Call {
        String mid, hu, model;
        long time, in, cr, cw, out, reason, ctx, dur, end;
        boolean ask;
    }

    static final class Seg {
        String kind, mid, name, sub, input, output;
        long start, end;
        boolean err, run;
    }

    static final class Calls {
        List<Call> calls = new ArrayList<>();
        List<Seg> segs = new ArrayList<>();
    }

    static final class Price {
        boolean on;
        double price;
    }

    /** Token prices, $ per 1M tokens: global per kind plus per-model overrides. */
    static final class Prices {
        Map<String, Price> cost = new LinkedHashMap<>();
        Map<String, Map<String, Double>> mcost = new LinkedHashMap<>();

        double of(Sums t, String model) {
            if (t == null) return 0;
            Map<String, Double> o = model == null ? null : mcost.get(model);
            return part("in", t.in, o) + part("out", t.out, o) + part("reason", t.reason, o)
                    + part("cw", t.cw, o) + part("cr", t.cr, o);
        }

        private double part(String k, long n, Map<String, Double> o) {
            Price p = cost.get(k);
            if (p == null || !p.on) return 0;
            double v = o != null && o.get(k) != null ? o.get(k) : p.price;
            return n / 1e6 * v;
        }

        /** A session's cost with its subagents, by model where the tree tells. */
        double node(Node n) {
            if (n.bymodel != null && !n.bymodel.isEmpty()) {
                double s = 0;
                for (Map.Entry<String, Sums> e : n.bymodel.entrySet()) s += of(e.getValue(), e.getKey());
                return s;
            }
            return of(n.subtree, null);
        }

        double call(Call c) {
            Sums t = new Sums();
            t.in = c.in;
            t.out = c.out;
            t.reason = c.reason;
            t.cr = c.cr;
            t.cw = c.cw;
            return of(t, c.model);
        }
    }

    // ---- requests ----

    List<Node> tree() throws IOException {
        return GSON.fromJson(get("/api/tree"), new TypeToken<List<Node>>() {}.getType());
    }

    /** The tree with each node's beats from beatsFrom (ms epoch) on. */
    List<Node> tree(long beatsFrom) throws IOException {
        return GSON.fromJson(get("/api/tree?beats=" + beatsFrom), new TypeToken<List<Node>>() {}.getType());
    }

    Calls calls(String sessionId) throws IOException {
        Calls c = GSON.fromJson(get("/api/calls/" + enc(sessionId)), Calls.class);
        if (c.calls == null) c.calls = new ArrayList<>();
        if (c.segs == null) c.segs = new ArrayList<>();
        return c;
    }

    JsonObject trigger(String mid) throws IOException {
        return GSON.fromJson(get("/api/trigger/" + enc(mid)), JsonObject.class);
    }

    List<String> prompt(String sessionId) throws IOException {
        JsonObject o = GSON.fromJson(get("/api/prompt/" + enc(sessionId)), JsonObject.class);
        List<String> out = new ArrayList<>();
        if (o != null && o.has("texts") && o.get("texts").isJsonArray()) {
            for (JsonElement e : o.getAsJsonArray("texts")) out.add(e.getAsString());
        }
        return out;
    }

    Prices prices() throws IOException {
        Prices p = GSON.fromJson(get("/api/prices"), Prices.class);
        if (p.mcost == null) p.mcost = new LinkedHashMap<>();
        return p;
    }

    /** POST /api/export; returns the server's reply. */
    JsonObject export(List<String> ids, String dir) throws IOException {
        Map<String, Object> body = Map.of("ids", ids, "dir", dir);
        return GSON.fromJson(post("/api/export", GSON.toJson(body)), JsonObject.class);
    }

    private String get(String path) throws IOException {
        return send(HttpRequest.newBuilder(URI.create(base + path)).timeout(Duration.ofSeconds(20)).GET().build());
    }

    private String post(String path, String json) throws IOException {
        return send(HttpRequest.newBuilder(URI.create(base + path)).timeout(Duration.ofSeconds(60))
                .header("Content-Type", "application/json")
                .POST(HttpRequest.BodyPublishers.ofString(json)).build());
    }

    private String send(HttpRequest req) throws IOException {
        try {
            HttpResponse<String> r = http.send(req, HttpResponse.BodyHandlers.ofString());
            if (r.statusCode() >= 400) {
                String msg = r.body();
                try {
                    JsonObject o = GSON.fromJson(msg, JsonObject.class);
                    if (o != null && o.has("error")) msg = o.get("error").getAsString();
                } catch (RuntimeException ignored) {
                    // not JSON
                }
                throw new IOException("HTTP " + r.statusCode() + ": " + msg);
            }
            return r.body();
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new IOException("interrupted", e);
        }
    }

    static String enc(String s) {
        return URLEncoder.encode(s, StandardCharsets.UTF_8).replace("+", "%20");
    }
}
