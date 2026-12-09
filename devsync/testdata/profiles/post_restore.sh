#!/bin/sh
# Example post_restore hook for devsync.
#
# Runs after `devsync restore --all` succeeds. The following env vars
# are set by devsync at invocation time:
#   DEVSYNC_ACTIVE_PROFILE  - the name of the active profile
#   DEVSYNC_MACHINE_ID      - this machine's UUID
#
# Use this hook to e.g. reload shells, restart daemons, or send a
# notification. Exit non-zero to surface a warning to the user (the
# restore itself is considered successful; only the hook failed).

set -eu

PROFILE="${DEVSYNC_ACTIVE_PROFILE:-unknown}"
MACHINE="${DEVSYNC_MACHINE_ID:-unknown}"

echo "post_restore: profile=$PROFILE machine=$MACHINE"

# Example: reload bashrc in any open interactive shells (best effort).
if command -v pkill >/dev/null 2>&1; then
    pkill -HUP -x bash 2>/dev/null || true
fi

exit 0
