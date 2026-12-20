import glob
import os
import subprocess
import tempfile
import time

OUT_DIR = "/var/lib/node-exporter-textfile"
SRS_PATH = "/var/lib/split-vpn/antizapret.srs"

RULESET_UNIT = "split-vpn-ruleset.service"
VPN_UNIT = "split-vpn.service"
AGE_HELP = "age of antizapret.srs in seconds"
ACTIVE_HELP = "split-vpn.service active(1)/inactive(0)"
EXIT_HELP = "last ruleset exit status"
DOMAINS_HELP = "domains in last ruleset"
SUBNETS_HELP = "subnets in last ruleset"
RESTARTS_HELP = "NRestarts of split-vpn.service"
PPP_HELP = "ppp0 present (ISP up)"


def emit(out, name, help_text, value):
    line = f"# HELP {name} {help_text}\n# TYPE {name} gauge\n"
    out.write(f"{line}{name} {value}\n")


def ruleset_counts():
    args = ["journalctl", "-u", RULESET_UNIT, "-o", "cat", "--since", "-48h"]
    journal = subprocess.run(args, capture_output=True, text=True).stdout
    lines = [line for line in journal.splitlines() if "antizapret:" in line]
    if not lines:
        return 0, 0
    nums = [int(s) for s in lines[-1].split() if s.isdigit()]
    return nums[0], nums[1]


def show(unit, prop, default):
    args = ["systemctl", "show", unit, f"-p{prop}", "--value"]
    out = subprocess.run(args, capture_output=True, text=True).stdout
    return out.strip() or default


def main() -> None:
    os.makedirs(OUT_DIR, exist_ok=True)
    for stale in glob.glob(os.path.join(OUT_DIR, ".split-vpn.*")):
        try:
            os.remove(stale)
        except OSError:
            pass
    fd, tmp = tempfile.mkstemp(prefix=".split-vpn.", dir=OUT_DIR)
    now = int(time.time())

    with os.fdopen(fd, "w") as out:
        if os.path.isfile(SRS_PATH):
            mtime = int(os.stat(SRS_PATH).st_mtime)
            emit(out, "split_vpn_ruleset_mtime_seconds",
                 "epoch mtime of antizapret.srs", mtime)
            emit(out, "split_vpn_ruleset_age_seconds", AGE_HELP, now - mtime)
        else:
            emit(out, "split_vpn_ruleset_age_seconds", AGE_HELP, -1)

        domains, subnets = ruleset_counts()
        emit(out, "split_vpn_ruleset_domains", DOMAINS_HELP, domains)
        emit(out, "split_vpn_ruleset_subnets", SUBNETS_HELP, subnets)

        restarts = show(VPN_UNIT, "NRestarts", "0")
        emit(out, "split_vpn_nrestarts", RESTARTS_HELP, restarts)
        status = show(RULESET_UNIT, "ExecMainStatus", "255")
        emit(out, "split_vpn_ruleset_last_exit", EXIT_HELP, status)

        args = ["systemctl", "is-active", VPN_UNIT]
        active = subprocess.run(args, capture_output=True, text=True).stdout
        up = int(active.strip() == "active")
        emit(out, "split_vpn_service_active", ACTIVE_HELP, up)

        ppp_up = int(os.path.isdir("/sys/class/net/ppp0"))
        emit(out, "split_vpn_ppp_interface_up", PPP_HELP, ppp_up)
        emit(out, "split_vpn_metrics_up", "metrics writer ran successfully", 1)

    os.chmod(tmp, 0o644)  # node_exporter читает от своего юзера
    os.replace(tmp, os.path.join(OUT_DIR, "split-vpn.prom"))


if __name__ == "__main__":
    main()
