#!/usr/bin/env bash
set -euo pipefail

release=$(dirname "$(realpath "$0")")/release.sh
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
cd "$work"
mkdir -p origin/deploy bin runtime
git -C origin init -q -b main
git -C origin config user.name Fixture
git -C origin config user.email fixture@example.invalid
cat > origin/deploy/build.sh <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ $3 == --image-name ]]; then
    git show "$2:$1"
else
    printf 'build %s\n' "$1" >> "$FIXTURE/events"
fi
EOF
commit() {
    printf '%s\n' "$1" > origin/backend
    printf '%s\n' "$2" > origin/frontend
    git -C origin add .
    git -C origin commit -qm "$1 $2"
    git -C origin rev-parse HEAD
}
stale=$(commit old-backend old-frontend)
main=$(commit new-backend new-frontend)
git init -q checkout
git -C checkout remote add origin "$work/origin"

cat > bin/docker <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ $1 == inspect ]]; then
    cat "$FIXTURE/$4"
    exit
fi
shift 5
service=${!#}
case "$1" in
    ps) echo "$service" ;;
    exec) [[ ${FAIL_PROBE:-} != "$service" ]] ;;
    run)
        echo backup >> "$FIXTURE/events"
        if flock -n "$FIXTURE/.deploy.lock" true; then
            exit 1
        fi
        [[ ${FAIL_BACKUP:-} != yes ]]
        if [[ -n ${ADVANCE_TO:-} ]]; then
            git -C "$FIXTURE/../origin" update-ref refs/heads/main "$ADVANCE_TO"
        fi
        tar -czf - --files-from /dev/null
        ;;
    stop) echo "stop $service" >> "$FIXTURE/events" ;;
    up)
        image_var="${service^^}_IMAGE"
        image=${!image_var}
        echo "start $image" >> "$FIXTURE/events"
        printf '%s\n' "$image" > "$FIXTURE/$service"
        [[ "$image" != "${FAIL_IMAGE:-}" ]]
        ;;
    *) exit 2 ;;
esac
EOF
chmod +x bin/docker
export PATH="$work/bin:$PATH" FIXTURE="$work/runtime"

reset_runtime() {
    rm -f runtime/.actions-update runtime/.actions-release runtime/.actions-previous
    printf 'old-backend\n' > runtime/backend
    printf 'old-frontend\n' > runtime/frontend
    : > runtime/events
}

request() {
    SSH_ORIGINAL_COMMAND=$1 bash "$release" "$work/checkout" "$work/runtime"
}

expect_failure() {
    if request "$1"; then
        printf 'Unexpected release success for %s\n' "$1" >&2
        exit 1
    fi
}

reset_runtime
expect_failure 'main; id'
touch runtime/deploy-target
expect_failure "$main"
rm runtime/deploy-target
expect_failure "$stale"
[[ ! -s runtime/events ]]

FAIL_PROBE=http://127.0.0.1:8080/api/pilot/catalog expect_failure "$main"
[[ $(cat runtime/events) == $'build backend\nbuild frontend' ]]
[[ ! -e runtime/.actions-update ]]
: > runtime/events

request "$main"
diff -u <(printf '%s\n' 'build backend' 'build frontend' 'stop frontend' 'stop backend' backup \
    'start new-backend' 'start new-frontend') runtime/events
[[ $(head -n1 runtime/.actions-release) == "$main" ]]
archive=$(tail -n1 runtime/.actions-previous)
tar -tzf "runtime/$archive"
[[ ! -e runtime/.actions-update ]]
: > runtime/events
request "$main"
[[ ! -s runtime/events && $(tail -n1 runtime/.actions-previous) == "$archive" ]]

reset_runtime
FAIL_BACKUP=yes expect_failure "$main"
[[ $(cat runtime/backend) == old-backend && $(cat runtime/frontend) == old-frontend ]]
[[ ! -e runtime/.actions-update && ! -e runtime/.actions-release ]]

reset_runtime
FAIL_IMAGE=new-frontend expect_failure "$main"
[[ $(head -n1 runtime/.actions-update) == migration && ! -e runtime/.actions-release ]]
tar -tzf "runtime/$(tail -n1 runtime/.actions-update)"
[[ $(tail -n2 runtime/events) == $'stop frontend\nstop backend' ]]
: > runtime/events
expect_failure "$main"
[[ ! -s runtime/events ]]

reset_runtime
frontend_only=$(commit old-backend fe-only)
FAIL_IMAGE=fe-only expect_failure "$frontend_only"
diff -u <(printf '%s\n' 'build frontend' 'start fe-only' 'start old-frontend') runtime/events
[[ ! -e runtime/.actions-update && ! -e runtime/.actions-release ]]

reset_runtime
git -C origin update-ref refs/heads/main "$main"
git -C checkout update-ref -d refs/remotes/origin/main
ADVANCE_TO=$frontend_only expect_failure "$main"
diff -u <(printf '%s\n' 'build backend' 'build frontend' 'stop frontend' 'stop backend' backup \
    'start old-backend' 'start old-frontend') runtime/events
[[ $(cat runtime/backend) == old-backend && $(cat runtime/frontend) == old-frontend ]]
[[ ! -e runtime/.actions-update && ! -e runtime/.actions-release ]]
printf 'Release checks passed.\n'
