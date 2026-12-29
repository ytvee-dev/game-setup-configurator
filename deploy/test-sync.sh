#!/usr/bin/env bash
set -euo pipefail

sync=$(dirname "$(realpath "$0")")/sync.sh
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/bin" "$work/runtime" "$work/repo/deploy" "$work/data"
cd "$work"
git init -q -b main origin
git -C origin -c user.name=Fixture -c user.email=fixture@example.invalid commit -qm accepted --allow-empty
accepted=$(git -C origin rev-parse HEAD)
git -C origin -c user.name=Fixture -c user.email=fixture@example.invalid commit -qm next --allow-empty
latest=$(git -C origin rev-parse HEAD)
git -C repo init -q
git -C repo remote add origin "$work/origin"

# Install a copy so sync resolves the build fixture beside itself.
cp "$sync" repo/deploy/
cat > repo/deploy/build.sh <<'EOF'
#!/usr/bin/env bash
if [[ ${3:-} == --image-name ]]; then
    printf '%s:%s\n' "$1" "$2"
fi
EOF
cat > bin/docker <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ $1 == inspect ]]; then
    case "$3" in
        *Config.Image*) cat "$FIXTURE/$4:image" ;;
        *Health.Status*) cat "$FIXTURE/$4:health" ;;
    esac
    exit
fi
shift 5 # compose and its two options
action=$1
service=${!#}
case "$action" in
    ps) printf '%s\n' "$service" ;;
    up)
        var="${service^^}_IMAGE"
        image=${!var}
        printf '%s\n' "$image" > "$FIXTURE/$service:image"
        printf unhealthy > "$FIXTURE/$service:health"
        if [[ "$image" == "${FAIL_IMAGE:-}" ]]; then
            exit 1
        fi
        if [[ "$image" == "${INTERRUPT_IMAGE:-}" ]]; then
            kill -KILL "$PPID"
            exit 1
        fi
        printf healthy > "$FIXTURE/$service:health"
        if [[ "$image" == "${INTERRUPT_HEALTHY_IMAGE:-}" ]]; then
            kill -KILL "$PPID"
        fi
        ;;
    stop) printf stopped > "$FIXTURE/$service:health" ;;
    run)
        if [[ ${BACKUP_MODE:-} == fail ]]; then
            exit 1
        fi
        if [[ ${BACKUP_MODE:-} == interrupted ]]; then
            kill -KILL "$PPID"
            exit 1
        fi
        tar -czf - -C "$FIXTURE" frontend:health
        ;;
    *) exit 2 ;;
esac
EOF
chmod +x bin/docker
export PATH="$work/bin:$PATH" FIXTURE="$work/data"
for component in frontend backend; do
    printf '%s:%s' "$component" "$accepted" > "data/$component:image"
    printf healthy > "data/$component:health"
done

run_sync() {
    bash "$work/repo/deploy/sync.sh" "$1" "$work/repo" "$work/runtime"
}
expect_failure() {
    if run_sync "$1"; then
        printf 'Expected failure for %s\n' "$1" >&2
        exit 1
    fi
}
assert_release() {
    [[ $(cat "data/$1:image") == "$1:$2" ]]
    [[ $(cat "data/$1:health") == healthy ]]
}

expect_failure frontend
assert_release frontend "$accepted"
printf '%s\n' "$accepted" > runtime/deploy-target
run_sync frontend
assert_release frontend "$accepted"
printf 'main\n' > runtime/deploy-target

FAIL_IMAGE="frontend:$latest" expect_failure frontend
assert_release frontend "$accepted"
[[ ! -e runtime/.frontend-update ]]
INTERRUPT_IMAGE="frontend:$latest" expect_failure frontend
[[ -f runtime/.frontend-update ]]
expect_failure frontend
assert_release frontend "$accepted"
run_sync frontend
assert_release frontend "$latest"
printf unhealthy > data/frontend:health
expect_failure frontend
assert_release frontend "$accepted"
[[ ! -e runtime/.frontend-update ]]

BACKUP_MODE=fail expect_failure backend
assert_release backend "$accepted"
[[ ! -e runtime/.backend-update ]]
BACKUP_MODE=interrupted expect_failure backend
[[ -f runtime/.backend-update ]]
expect_failure backend
assert_release backend "$accepted"
[[ ! -e runtime/.backend-update ]]
[[ -z $(find runtime/backups -name '*.partial' -print) ]]
INTERRUPT_HEALTHY_IMAGE="backend:$latest" expect_failure backend
[[ -f runtime/.backend-update ]]
run_sync backend
[[ ! -e runtime/.backend-update ]]
assert_release backend "$latest"
assert_release frontend "$accepted"

printf '%s\n' "$accepted" > runtime/deploy-target
FAIL_IMAGE="backend:$accepted" expect_failure backend
[[ $(head -n1 runtime/.backend-update) == migration ]]
[[ $(cat data/backend:health) == stopped ]]
expect_failure backend
[[ -e runtime/.backend-update ]]
printf 'Passed pinned target, main opt-in, frontend recovery and backend backup/migration recovery cases.\n'
