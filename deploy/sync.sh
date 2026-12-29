#!/usr/bin/env bash
set -euo pipefail
umask 077

component=${1:?pass frontend or backend}
case "$component" in
    frontend|backend) ;;
    *) exit 2 ;;
esac
checkout=$(realpath "${2:?pass the repository directory}")
runtime=$(realpath "${3:?pass the runtime directory}")
build=$(dirname "$(realpath "$0")")/build.sh
cd "$runtime"
exec 9>.deploy.lock
flock -w 300 9

compose=(docker compose --env-file ./runtime.env --file ./compose.yaml)
pending=".$component-update"

write_state() {
    local path=$1 temp
    shift
    temp=$(mktemp "$path.XXXXXXXX") || return
    printf '%s\n' "$@" > "$temp" && mv -f -- "$temp" "$path"
}

start_release() {
    env "${component^^}_IMAGE=$1" "${compose[@]}" up \
        -d --no-deps --pull never --wait --wait-timeout 60 "$component"
}

recover_previous() {
    if [[ -n "$1" ]]; then
        start_release "$1" || return
    else
        "${compose[@]}" stop "$component" || return
    fi
    rm -- "$pending"
}

container=$("${compose[@]}" ps --all --quiet "$component")
previous=
if [[ -n "$container" ]]; then
    previous=$(docker inspect --format '{{.Config.Image}}' "$container")
fi

healthy() {
    [[ -n "$container" && $(docker inspect --format '{{.State.Health.Status}}' "$container") == healthy ]]
}

if [[ -f "$pending" ]]; then
    mapfile -t state < "$pending"
    case "${state[0]}" in
        frontend|backup)
            if [[ "${state[0]}" == backup ]]; then
                rm -f -- "${state[3]}.partial"
            fi
            recover_previous "${state[1]}"
            printf 'Recovered previous %s release. Retry to deploy.\n' "$component" >&2
            ;;
        migration)
            if [[ "$previous" == "${state[2]}" ]] && healthy; then
                rm -- "$pending"
                printf 'Completed interrupted backend update with healthy candidate.\n'
                exit 0
            fi
            # Compose removes the previous container before it starts a replacement.
            if [[ -n "${state[5]:-}" && "$container" == "${state[5]}" && "$previous" == "${state[1]}" ]]; then
                recover_previous "$previous"
                printf 'Recovered backend before candidate startup. Retry to deploy.\n' >&2
                exit 1
            fi
            printf 'Backend migration may have started. See %s for the image and backup.\n' "$pending" >&2
            ;;
        *) printf 'Unrecognized deployment state in %s.\n' "$pending" >&2 ;;
    esac
    exit 1
fi

if [[ ! -f deploy-target ]]; then
    printf 'Set deploy-target to an accepted main commit or explicitly opt in to main.\n' >&2
    exit 1
fi
target=$(cat deploy-target)
if [[ "$target" != main && ! "$target" =~ ^[0-9a-f]{40}$ ]]; then
    printf 'Invalid deploy-target. Use a full commit SHA or main.\n' >&2
    exit 1
fi
export GIT_TERMINAL_PROMPT=0
git -C "$checkout" fetch --no-tags origin refs/heads/main:refs/remotes/origin/main
main=$(git -C "$checkout" rev-parse refs/remotes/origin/main)
revision=$target
if [[ "$target" == main ]]; then
    revision=$main
else
    git -C "$checkout" merge-base --is-ancestor "$revision" "$main"
fi
image=$(cd "$checkout" && bash "$build" "$component" "$revision" --image-name)
if [[ "$previous" == "$image" ]]; then
    if healthy; then
        exit
    fi
    if [[ "$component" == frontend && -s .frontend-previous ]]; then
        rollback=$(cat .frontend-previous)
        if [[ "$rollback" != "$image" ]]; then
            write_state "$pending" frontend "$rollback" "$image"
            recover_previous "$rollback"
        fi
    fi
    exit 1
fi

(cd "$checkout" && bash "$build" "$component" "$revision")
printf '%s %s %s\n' "$component" "$revision" "$image"

if [[ "$component" == frontend ]]; then
    write_state "$pending" frontend "$previous" "$image"
    if start_release "$image"; then
        write_state .frontend-previous "$previous"
        rm -- "$pending"
        exit
    fi
    recover_previous "$previous"
    exit 1
fi

mkdir -p backups
partial=$(mktemp "backups/$revision.XXXXXXXX.tar.gz.partial")
archive=${partial%.partial}
write_state "$pending" backup "$previous" "$image" "$archive" "$revision"
if "${compose[@]}" stop backend &&
    BACKEND_IMAGE="${previous:-$image}" "${compose[@]}" run --rm --no-deps -T \
        --interactive=false --pull never --entrypoint tar backend -C /app/pb_data -czf - . > "$partial" &&
    tar -tzf "$partial" >/dev/null &&
    mv -- "$partial" "$archive"; then
    write_state "$pending" migration "$previous" "$image" "$archive" "$revision" "$container"
else
    rm -f -- "$partial"
    recover_previous "$previous"
    exit 1
fi
if start_release "$image"; then
    rm -- "$pending"
else
    "${compose[@]}" stop backend
    exit 1
fi
