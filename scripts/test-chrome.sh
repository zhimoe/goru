#!/bin/sh
# Run from the repository root on macOS. Use a disposable browser profile.
set -eu
browser=$(command -v agent-browser)
chrome=${CHROME_BIN:-"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"}
test -x "$chrome"
dir=$(mktemp -d /tmp/goru-qa.XXXXXX)
cleanup(){
 kill "$pid" 2>/dev/null || :
 wait "$pid" || :
 rm -rf "$dir"
}
"$chrome" --headless --disable-background-networking --no-first-run --disable-sync --remote-debugging-port=0 --user-data-dir="$dir/profile" about:blank > "$dir/log" 2>&1 &
pid=$!
trap cleanup EXIT
for i in $(seq 1 50); do test -s "$dir/profile/DevToolsActivePort" && break; sleep 0.1; done
port=$(head -1 "$dir/profile/DevToolsActivePort")
cat >"$dir/cli" <<END
#!/bin/sh
exec "$browser" --cdp $port "\$@"
END
chmod 700 "$dir/cli"
GORU_TEST_BROWSER="$dir/cli" go test -count=1 -v -run TestChrome ./internal/tools/browser
