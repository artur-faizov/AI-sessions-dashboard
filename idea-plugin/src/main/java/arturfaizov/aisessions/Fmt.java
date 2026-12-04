package arturfaizov.aisessions;

import java.time.Instant;
import java.time.LocalDate;
import java.time.ZoneId;
import java.time.format.DateTimeFormatter;
import java.util.Locale;

/** Number, money, duration and time formats, as in the web dashboard. */
final class Fmt {
    private static final DateTimeFormatter TIME = DateTimeFormatter.ofPattern("HH:mm:ss");
    private static final DateTimeFormatter DAY_TIME = DateTimeFormatter.ofPattern("MMM d, HH:mm", Locale.ENGLISH);

    private Fmt() {
    }

    static String tokens(long n) {
        long a = Math.abs(n);
        String s = n < 0 ? "-" : "";
        if (a >= 1_000_000) return s + String.format(Locale.ROOT, "%.1fM", a / 1e6);
        if (a >= 1_000) return s + String.format(Locale.ROOT, "%.1fk", a / 1e3);
        return s + a;
    }

    static String money(double v) {
        double a = Math.abs(v);
        if (a == 0) return "$0";
        if (a < 0.01) return String.format(Locale.ROOT, "$%.4f", v);
        if (a < 1e4) return String.format(Locale.ROOT, "$%.2f", v);
        if (a < 1e6) return String.format(Locale.ROOT, "$%.1fk", v / 1e3);
        return String.format(Locale.ROOT, "$%.1fM", v / 1e6);
    }

    static String duration(long ms) {
        if (ms <= 0) return "—";
        if (ms < 60_000) return Math.round(ms / 1e3) + "s";
        if (ms < 3_600_000) return String.format(Locale.ROOT, "%.1fm", ms / 6e4);
        return String.format(Locale.ROOT, "%.1fh", ms / 3.6e6);
    }

    /** "12s ago" … "3h ago", then a date. */
    static String ago(long ms, long now) {
        if (ms <= 0) return "—";
        long d = Math.max(0, now - ms);
        if (d < 60_000) return (d / 1000) + "s ago";
        if (d < 3_600_000) return (d / 60_000) + "m ago";
        if (d < 86_400_000) return (d / 3_600_000) + "h ago";
        return when(ms);
    }

    /** Time of day for today, else date and time. */
    static String when(long ms) {
        if (ms <= 0) return "—";
        var t = Instant.ofEpochMilli(ms).atZone(ZoneId.systemDefault());
        return t.toLocalDate().equals(LocalDate.now()) ? TIME.format(t) : DAY_TIME.format(t);
    }
}
