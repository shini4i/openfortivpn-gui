#!/bin/sh
set -e

# Stop and disable the service only on removal: deb passes "remove", rpm "0".
# An upgrade also runs the old package's preremove, and must keep the helper.
case "$1" in
    remove | 0) ;;
    *) exit 0 ;;
esac

if command -v systemctl >/dev/null 2>&1; then
    systemctl stop openfortivpn-gui-helper 2>/dev/null || true
    systemctl disable openfortivpn-gui-helper 2>/dev/null || true
fi

# Note: Do NOT remove the group - users may still be members

exit 0
