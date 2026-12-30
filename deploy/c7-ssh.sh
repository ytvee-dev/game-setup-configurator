#!/usr/bin/env bash
set +x
set -euo pipefail
umask 077

fail() {
    printf '%s\n' "$1" >&2
    exit 1
}

case "${1:-}" in
    probe) command=c7-route-check ;;
    release)
        digest='^sha256:[0-9a-f]{64}$'
        [[ ${GITHUB_SHA:-} =~ ^[0-9a-f]{40}$ && ${CI_BACKEND_ID:-} =~ $digest &&
            ${CI_FRONTEND_ID:-} =~ $digest ]] || fail "Invalid release identity."
        command="$GITHUB_SHA $CI_BACKEND_ID $CI_FRONTEND_ID"
        ;;
    *) fail "Unknown c7 SSH operation." ;;
esac

[[ -n ${C7_GATEWAY_KEY:-} && -n ${C7_SSH_KEY:-} && -n ${C7_KNOWN_HOSTS:-} ]] ||
    fail "Configure the c7 environment credentials and host keys."
for host in "${C7_GATEWAY_HOST:-}" "${C7_SSH_HOST:-}"; do
    [[ $host =~ ^[a-zA-Z0-9][a-zA-Z0-9.-]*$ ]] || fail "Invalid c7 SSH hostname."
done
for user in "${C7_GATEWAY_USER:-}" "${C7_SSH_USER:-}"; do
    [[ $user =~ ^[a-z_][a-z0-9_-]*$ ]] || fail "Invalid c7 SSH username."
done
[[ ${C7_GATEWAY_PORT:-} =~ ^[1-9][0-9]{0,4}$ ]] && (( C7_GATEWAY_PORT <= 65535 )) ||
    fail "C7_GATEWAY_PORT must be a decimal port in 1–65535."

dir=$(mktemp -d)
trap 'rm -rf -- "$dir"' EXIT
printf '%s\n' "$C7_GATEWAY_KEY" > "$dir/gateway-key"
printf '%s\n' "$C7_SSH_KEY" > "$dir/key"
# Allow only exact aliases with one pinned Ed25519 key per hop.
if ! printf '%s\n' "$C7_KNOWN_HOSTS" | tr -d '\r' | awk '
    NF == 0 { next }
    ($1 != "c7-gateway" && $1 != "c7-target") || NF != 3 ||
        $2 != "ssh-ed25519" || $3 !~ /^[A-Za-z0-9+\/=]+$/ { invalid = 1; next }
    { seen[$1]++; keys[$3]++; if (keys[$3] > 1) invalid = 1; print }
    END { if (invalid || seen["c7-gateway"] != 1 || seen["c7-target"] != 1) exit 1 }
' > "$dir/known_hosts"; then
    fail "Pin exactly one Ed25519 public key for each c7 SSH alias."
fi
while read -r _ key_type key; do
    printf '%s %s\n' "$key_type" "$key" | ssh-keygen -lf - >/dev/null 2>&1 ||
        fail "Invalid Ed25519 host key in C7_KNOWN_HOSTS."
done < "$dir/known_hosts"
unset C7_GATEWAY_KEY C7_SSH_KEY C7_KNOWN_HOSTS

cat > "$dir/config" <<EOF
Host c7-gateway
  HostName $C7_GATEWAY_HOST
  Port $C7_GATEWAY_PORT
  HostKeyAlias c7-gateway
  User $C7_GATEWAY_USER
  IdentityFile $dir/gateway-key
Host c7-target
  HostName $C7_SSH_HOST
  Port 22
  HostKeyAlias c7-target
  User $C7_SSH_USER
  IdentityFile $dir/key
  ProxyJump c7-gateway
Host *
  UserKnownHostsFile $dir/known_hosts
  GlobalKnownHostsFile /dev/null
  HostKeyAlgorithms ssh-ed25519
  StrictHostKeyChecking yes
  VerifyHostKeyDNS no
  UpdateHostKeys no
  IdentitiesOnly yes
  IdentityAgent none
  BatchMode yes
  ConnectTimeout 15
  ServerAliveInterval 15
  ServerAliveCountMax 4
EOF

# Public job logs receive fixed messages only. SSH diagnostics can expose addresses or keys.
if ! ssh -F "$dir/config" -T c7-target "$command" > "$dir/response" 2>/dev/null; then
    fail "c7 SSH operation failed. Ask the operator to check the gateway and c7 records."
fi
if [[ $1 == probe ]]; then
    [[ $(cat "$dir/response") == c7-route-ok ]] || fail "Unexpected response from the c7 route check."
    printf '%s\n' 'c7 SSH route verified.'
else
    printf 'c7 release finished for %s.\n' "$GITHUB_SHA"
fi
