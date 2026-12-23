"""Local Haven adapter. Only a fixed, ordered vector of 16 verdicts leaves Python."""
import contextlib
import os
from pathlib import Path
import platform
import sys

if sys.version_info < (3, 10) or not (sys.flags.isolated and sys.flags.no_site):
    raise SystemExit(2)
sys.path.insert(0, str(Path(__file__).resolve().parent))
import environment_report as er
import network_monitor
import share_report


# These IDs are paired by position with kitLabels in kit.go. Reject new,
# removed or reordered checks until both ends have been reviewed together.
CHECK_IDS = (
    "network_collector", "routing_and_ipv6_surface", "system_dns_observations",
    "firewall_and_fail_closed", "live_dns", "live_ipv6", "live_disconnect",
    "live_wifi", "live_monitor", "host_client_boundary", "cli_anti_telemetry_switches",
    "cli_content_logging", "local_mcp_host_bridges", "claude_local_data_audit",
    "exit_ip_reputation", "runtime_environment_and_policy_boundaries",
)


def run(mode):
    if mode not in ("offline", "observe"):
        raise ValueError("Unsupported mode")
    if tuple(share_report.CHECK_LABELS_ZH) != CHECK_IDS:
        raise ValueError("Unsupported check list")
    home = Path.home()
    report = er.build_report(platform.system(), config_dir=home / ".claude",
                             project_dir=home / "HavenLocal-Work")
    if report.get("kitVersion") != er.KIT_VERSION or report.get("schemaVersion") != 2:
        raise ValueError("Unsupported report")
    if mode == "observe":
        er.attach_monitor(report, network_monitor.collect(30))
    status = share_report._conclusions(report)
    if set(status) != set(CHECK_IDS):
        raise ValueError("Unexpected check IDs")
    return "".join({"pass": "1", "gap": "2", "unknown": "0"}[status[k]] for k in CHECK_IDS)


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit(2)
    with open(os.devnull, "w") as muted, contextlib.redirect_stdout(muted):
        result = run(sys.argv[1])
    print(result)

