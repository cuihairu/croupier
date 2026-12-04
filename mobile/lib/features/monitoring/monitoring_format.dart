/// Numeric display formatting for the monitoring domain (bytes / durations / percentages).
library;

/// Humanized bytes: B/KB/MB/GB/TB, base 1024, one decimal place (whole numbers carry no .0).
String formatBytes(int bytes) {
  if (bytes < 1024) return '${bytes}B';
  const units = ['KB', 'MB', 'GB', 'TB', 'PB'];
  var value = bytes.toDouble();
  // unit = the unit index at (divisions - 1) (the first division lands on KB).
  var unit = -1;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  final text = value >= 100 || value == value.roundToDouble()
      ? value.round().toString()
      : value.toStringAsFixed(1);
  return '$text${units[unit]}';
}

/// Humanized uptime: x days x hours / x hours x minutes / x minutes / x seconds (two-level precision).
String formatUptime(int seconds) {
  if (seconds <= 0) return '-';
  final days = seconds ~/ 86400;
  final hours = (seconds % 86400) ~/ 3600;
  final minutes = (seconds % 3600) ~/ 60;
  final secs = seconds % 60;
  if (days > 0) return '$days天$hours小时';
  if (hours > 0) return '$hours小时$minutes分钟';
  if (minutes > 0) return '$minutes分钟';
  return '$secs秒';
}

/// Percentages: one decimal place (whole numbers carry no .0).
String formatPercent(double pct) {
  return pct == pct.roundToDouble()
      ? pct.round().toString()
      : pct.toStringAsFixed(1);
}

/// Relative time ("3 minutes ago"): on a parse failure it falls back to the raw text.
/// A lastSeen without a timezone suffix is read in the local timezone (the deployment shape where server and display share one machine).
String formatRelativeTime(String raw) {
  if (raw.isEmpty) return '-';
  final time = DateTime.tryParse(raw);
  if (time == null) return raw;
  final diff = DateTime.now().difference(time);
  if (diff.inSeconds < 60) return '刚刚';
  if (diff.inMinutes < 60) return '${diff.inMinutes} 分钟前';
  if (diff.inHours < 24) return '${diff.inHours} 小时前';
  return '${diff.inDays} 天前';
}
