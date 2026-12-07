#!/usr/bin/env bash
# End-to-end test of creating, editing and deleting events and contacts through the real
# web interface, against a real Radicale server with the same rights rules as the LSE
# mail server (a user may only touch /<user>/ and /<user>/<collection>/).
#
#   LUMANET_RADICALE_LIB=/tmp/radicale-lib scripts/ui-dav-e2e.sh [path-to-lumanet-binary]
#
# Needs python3, curl, node 22+ and chromium.
set -euo pipefail
BIN=${1:-./dist/lumanet}
LIB=${LUMANET_RADICALE_LIB:?set LUMANET_RADICALE_LIB to a folder with radicale installed}
T=$(mktemp -d); trap 'kill $(jobs -p) 2>/dev/null || true; rm -rf "$T"' EXIT
PORT=$((20000 + RANDOM % 10000))

printf 'tester:s3cret\n' > "$T/users"
printf '[principal]\nuser: .+\ncollection: {user}\npermissions: RW\n\n[calendars]\nuser: .+\ncollection: {user}/[^/]+\npermissions: RrWw\n' > "$T/rights"
PYTHONPATH="$LIB" python3 -m radicale --server-hosts "127.0.0.1:$PORT" --storage-filesystem-folder "$T/data" \
  --auth-type htpasswd --auth-htpasswd-filename "$T/users" --auth-htpasswd-encryption plain \
  --rights-type from_file --rights-file "$T/rights" --logging-level warning &
for _ in $(seq 50); do curl -s -o /dev/null "http://127.0.0.1:$PORT/" && break; sleep 0.2; done
curl -s -u tester:s3cret -X MKCALENDAR -H 'Content-Type: application/xml' --data \
 '<?xml version="1.0"?><C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:set><D:prop><D:displayname>Calendar</D:displayname><C:supported-calendar-component-set><C:comp name="VEVENT"/></C:supported-calendar-component-set></D:prop></D:set></C:mkcalendar>' \
 "http://127.0.0.1:$PORT/tester/Calendar/" -o /dev/null -w "calendar created: %{http_code}\n"

export LUMANET_HOME="$T/home" LUMANET_PASSWORD_TEST=s3cret
mkdir -p "$LUMANET_HOME"
cat > "$LUMANET_HOME/config.json" <<EOF
{"accounts":[{"name":"test","email":"tester@example.org","username":"tester","host":"127.0.0.1","port":1,"dav_url":"http://127.0.0.1:$PORT/radicale-less/"}]}
EOF
sed -i "s#radicale-less/##" "$LUMANET_HOME/config.json"
"$BIN" sync --only calendar,contacts
"$BIN" ui --no-browser > "$T/ui.log" 2>&1 &
sleep 2
LINK=$(grep -o 'http://127.0.0.1:[0-9]*/?t=[0-9a-f]*' "$T/ui.log" | head -1)
node "$(dirname "$0")/ui-dav-e2e.mjs" "$LINK" "http://127.0.0.1:$PORT" "$T"
