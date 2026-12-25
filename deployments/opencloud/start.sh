#!/bin/sh
# Creates the instance's own keys on the first start, then runs the server.
set -eu
[ -f /etc/opencloud/opencloud.yaml ] || opencloud init --insecure yes >/dev/null
exec opencloud server
