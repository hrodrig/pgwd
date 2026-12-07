#!/bin/sh
# prerm: stop and disable pgwd only on full removal.
# Debian passes remove/deconfigure; RPM passes 0 on erase. Upgrades must leave units enabled.
set -e
remove=0
case "$1" in
    remove|deconfigure|0) remove=1 ;;
esac
if [ "$remove" -eq 1 ] && command -v systemctl >/dev/null 2>&1; then
    systemctl stop pgwd.service 2>/dev/null || true
    systemctl stop pgwd.timer 2>/dev/null || true
    systemctl disable pgwd.service 2>/dev/null || true
    systemctl disable pgwd.timer 2>/dev/null || true
fi
