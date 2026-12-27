#!/bin/sh
set -e

# Create system group for socket access (if not exists)
# Handle TOCTOU race: attempt creation, verify on failure
if ! getent group openfortivpn-gui >/dev/null 2>&1; then
    if ! groupadd -r openfortivpn-gui 2>/dev/null; then
        # groupadd failed - check if another process created it
        if ! getent group openfortivpn-gui >/dev/null 2>&1; then
            echo "Error: Failed to create openfortivpn-gui group" >&2
            exit 1
        fi
    fi
fi

# Reload systemd to pick up new service file. On upgrade (deb: "configure" with
# the old version, rpm: "2"), restart a running helper so it serves the new
# binary: the GUI and helper protocol must match. This drops a live tunnel.
if command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload || true
    if { [ "$1" = "configure" ] && [ -n "$2" ]; } || [ "$1" = "2" ]; then
        systemctl try-restart openfortivpn-gui-helper || true
    fi
fi

# Refresh the icon cache so the app icon shows up immediately
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
    gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
fi

# Refresh the desktop database so the .desktop entry is picked up
if command -v update-desktop-database >/dev/null 2>&1; then
    update-desktop-database -q /usr/share/applications || true
fi

# Print post-install instructions (no auto-enable for security)
echo ""
echo "openfortivpn-gui installed successfully."
echo ""
echo "To enable passwordless VPN operations:"
echo "  1. Add your user to the group: sudo usermod -aG openfortivpn-gui \$USER"
echo "  2. Log out and back in"
echo "  3. Enable the helper: sudo systemctl enable --now openfortivpn-gui-helper"
echo ""

exit 0
