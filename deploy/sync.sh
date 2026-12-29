#!/usr/bin/env bash
set -euo pipefail
umask 077

component=${1:?pass frontend or backend}
case "$component" in
    frontend|backend) ;;
    *) exit 2 ;;
esac
checkout=${2:?pass the repository directory}
runtime=${3:?pass the runtime directory}
cd "$runtime"
exec 9>.deploy.lock
flock -w 300 9

compose=(docker compose --env-file ./runtime.env --file ./compose.yaml)
build=$(dirname "$(realpath "$0")")/build.sh
export GIT_TERMINAL_PROMPT=0
git -C "$checkout" fetch --no-tags origin refs/heads/main:refs/remotes/origin/main
revision=$(git -C "$checkout" rev-parse refs/remotes/origin/main)
image=$(cd "$checkout" && bash "$build" "$component" "$revision" --image-name)
container=$("${compose[@]}" ps --all --quiet "$component")
previous=
if [[ -n "$container" ]]; then
    previous=$(docker inspect --format '{{.Config.Image}}' "$container")
fi

if [[ "$component" == backend && -e .backend-update ]]; then
    printf 'Backend requires operator recovery; see .backend-update.\n' >&2
    exit 1
fi
if [[ "$previous" == "$image" ]]; then
    [[ $(docker inspect --format '{{.State.Health.Status}}' "$container") == healthy ]]
    exit
fi

(cd "$checkout" && bash "$build" "$component" "$revision")
printf '%s %s %s\n' "$component" "$revision" "$image"

if [[ "$component" == frontend ]]; then
    if FRONTEND_IMAGE="$image" "${compose[@]}" up -d --no-deps --pull never --wait --wait-timeout 60 frontend; then
        exit
    fi
    if [[ -n "$previous" ]]; then
        FRONTEND_IMAGE="$previous" "${compose[@]}" up -d --no-deps --pull never --wait --wait-timeout 60 frontend
    else
        "${compose[@]}" stop frontend
    fi
    exit 1
fi

mkdir -p backups
archive=$(mktemp "backups/$revision.XXXXXXXX.tar.gz")
printf 'revision=%s\nprevious_image=%s\ncandidate_image=%s\nbackup=%s\n' \
    "$revision" "$previous" "$image" "$archive" > .backend-update
"${compose[@]}" stop backend
BACKEND_IMAGE="${previous:-$image}" "${compose[@]}" run --rm --no-deps -T \
    --interactive=false --pull never --entrypoint tar backend -C /app/pb_data -czf - . > "$archive"
tar -tzf "$archive" >/dev/null
if BACKEND_IMAGE="$image" "${compose[@]}" up -d --no-deps --pull never --wait --wait-timeout 60 backend; then
    rm .backend-update
else
    "${compose[@]}" stop backend
    exit 1
fi
