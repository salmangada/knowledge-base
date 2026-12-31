#!/usr/bin/env sh
# Stops the process of this user listening on a TCP port: stop-port.sh <port> <name>
port="$1"
name="${2:-process}"
pids=$(lsof -t -iTCP:"$port" -sTCP:LISTEN 2>/dev/null)
if [ -z "$pids" ]; then
  echo "$name: nothing listening on port $port"
  exit 0
fi
kill $pids && echo "$name: stopped (port $port, pid $(echo $pids))"
