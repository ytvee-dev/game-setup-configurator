#!/usr/bin/env bash
set -euo pipefail

deploy=$(dirname "$(realpath "$0")")
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export REAL_SSH
REAL_SSH=$(command -v ssh)
export SSH_FIXTURE="$work"
mkdir "$work/bin"
ssh-keygen -q -t ed25519 -N '' -f "$work/gateway"
ssh-keygen -q -t ed25519 -N '' -f "$work/target"
export C7_GATEWAY_HOST=gateway.example.invalid C7_SSH_HOST=target.example.invalid
export C7_GATEWAY_USER=fixture_jump C7_SSH_USER=fixture_c7 C7_GATEWAY_PORT=4242
export C7_GATEWAY_KEY=fixture-private-placeholder C7_SSH_KEY=fixture-private-placeholder
awk '{print "c7-gateway", $1, $2}' "$work/gateway.pub" > "$work/expected-pins"
awk '{print "c7-target", $1, $2}' "$work/target.pub" >> "$work/expected-pins"
export C7_KNOWN_HOSTS
C7_KNOWN_HOSTS=$(cat "$work/expected-pins")

cat > "$work/bin/ssh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
touch "$SSH_FIXTURE/called"
[[ $# == 5 && $1 == -F && $3 == -T && $4 == c7-target ]]
config_dir=$(dirname "$2")
cmp "$SSH_FIXTURE/expected-pins" "$config_dir/known_hosts"
gateway=$("$REAL_SSH" -G -F "$2" c7-gateway 2>/dev/null)
target=$("$REAL_SSH" -G -F "$2" c7-target 2>/dev/null)
grep -qx "port $C7_GATEWAY_PORT" <<< "$gateway"
grep -qx 'port 22' <<< "$target"
grep -qx 'proxyjump c7-gateway' <<< "$target"
for alias in c7-gateway c7-target; do
    settings=$("$REAL_SSH" -G -F "$2" "$alias" 2>/dev/null)
    grep -qx "hostkeyalias $alias" <<< "$settings"
    grep -qx 'hostkeyalgorithms ssh-ed25519' <<< "$settings"
    grep -qx 'stricthostkeychecking true' <<< "$settings"
done
printf '%s\n' "$5" > "$SSH_FIXTURE/command"
if [[ ${SSH_FIXTURE_FAILURE:-} == yes ]]; then
    printf '%s\n' "$C7_GATEWAY_HOST" >&2
    exit 255
fi
printf '%s\n' 'c7-route-ok'
EOF
chmod +x "$work/bin/ssh"
export PATH="$work/bin:$PATH"

bash "$deploy/c7-ssh.sh" probe
[[ $(cat "$work/command") == c7-route-check ]]
[[ $(SSH_ORIGINAL_COMMAND=c7-route-check bash "$deploy/release.sh" "$work/no-checkout" "$work/no-runtime") == c7-route-ok ]]
[[ ! -e "$work/no-runtime" ]]

export GITHUB_SHA CI_BACKEND_ID CI_FRONTEND_ID
printf -v GITHUB_SHA '%040d' 1
printf -v CI_BACKEND_ID 'sha256:%064d' 2
printf -v CI_FRONTEND_ID 'sha256:%064d' 3
C7_GATEWAY_PORT=65535 bash "$deploy/c7-ssh.sh" release
[[ $(cat "$work/command") == "$GITHUB_SHA $CI_BACKEND_ID $CI_FRONTEND_ID" ]]

expect_failure() {
    if bash "$deploy/c7-ssh.sh" probe > "$work/output" 2>&1; then
        printf 'Expected the c7 SSH operation to fail.\n' >&2
        exit 1
    fi
}

rm -- "$work/called"
for port in '' 0 -1 +22 00022 65536 100000 2e3 '22 extra' $'22\nProxyCommand false'; do
    C7_GATEWAY_PORT=$port expect_failure
    [[ ! -e "$work/called" ]]
done
C7_KNOWN_HOSTS=$(head -n1 "$work/expected-pins") expect_failure
[[ ! -e "$work/called" ]]
C7_KNOWN_HOSTS=$(sed 's/^c7-target/*/' "$work/expected-pins") expect_failure
[[ ! -e "$work/called" ]]
SSH_FIXTURE_FAILURE=yes expect_failure
[[ -e "$work/called" ]]
! grep -Fq "$C7_GATEWAY_HOST" "$work/output"
printf 'c7 SSH checks passed.\n'
