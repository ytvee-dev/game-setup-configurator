#!/usr/bin/env bash
set -euo pipefail
umask 077

# Install outside the checkout and invoke as an SSH forced command with fixed paths.
checkout=$(realpath "${1:?pass the repository directory}")
runtime=$(realpath "${2:?pass the runtime directory}")
revision=${SSH_ORIGINAL_COMMAND:-}
[[ $# == 2 && "$revision" =~ ^[0-9a-f]{40}$ ]] || exit 2
cd "$runtime"
exec 9>.deploy.lock
flock -w 1200 9

fail() {
    printf '%s\n' "$*" >&2
    exit 1
}

for marker in deploy-target .frontend-update .backend-update .actions-update; do
    [[ ! -e "$marker" ]] || fail "Release blocked by $marker. See the c7 runbook."
done

export GIT_TERMINAL_PROMPT=0
assert_main() {
    git -C "$checkout" fetch --no-tags origin refs/heads/main:refs/remotes/origin/main &&
        [[ $(git -C "$checkout" rev-parse refs/remotes/origin/main) == "$revision" ]]
}

build() {
    git -C "$checkout" show "$revision:deploy/build.sh" |
        (cd "$checkout" && bash -s -- "$1" "$revision" "${2:-}")
}

compose=(docker compose --env-file ./runtime.env --file ./compose.yaml)
run_compose() {
    BACKEND_IMAGE=$1 FRONTEND_IMAGE=$2 "${compose[@]}" "${@:3}"
}

current_image() {
    local container
    container=$("${compose[@]}" ps --all --quiet "$1") || return
    [[ -n "$container" ]] || return 1
    docker inspect --format '{{.Config.Image}}' "$container"
}

health() {
    local path
    for path in /configurator /api/health /api/pilot/catalog; do
        "${compose[@]}" exec -T frontend wget -T 10 -q -O /dev/null "http://127.0.0.1:8080$path" ||
            return 1
    done
}

start() {
    run_compose "$1" "$2" up -d --no-deps --pull never --wait --wait-timeout 60 "$3"
}

write_state() {
    local path=$1 temp
    shift
    temp=$(mktemp "$path.XXXXXXXX") || return
    if ! printf '%s\n' "$@" > "$temp" || ! mv -fT -- "$temp" "$path"; then
        rm -f -- "$temp"
        return 1
    fi
}

assert_main || fail "Could not confirm $revision as the head of main."
old_backend=$(current_image backend)
old_frontend=$(current_image frontend)
backend=$(build backend --image-name)
frontend=$(build frontend --image-name)
if [[ "$backend" != "$old_backend" ]]; then
    build backend >&2
fi
if [[ "$frontend" != "$old_frontend" ]]; then
    build frontend >&2
fi
health || fail "Current UI, API or catalog check failed."
assert_main || fail "Could not confirm $revision as the head of main."

archive=
record_pending() {
    write_state .actions-update "$1" "$revision" "$old_backend" "$old_frontend" "$backend" "$frontend" "$archive"
}

recover_backup_phase() {
    if start "$old_backend" "$old_frontend" backend &&
        start "$old_backend" "$old_frontend" frontend && health; then
        rm -- .actions-update
    fi
}

if [[ "$backend" != "$old_backend" ]]; then
    mkdir -p backups
    partial=$(mktemp "backups/$revision.XXXXXXXX.tar.gz.partial")
    archive=${partial%.partial}
    record_pending backup
    # Keep the UI offline while the backend changes, even for backend-only updates.
    if ! "${compose[@]}" stop frontend || ! "${compose[@]}" stop backend ||
        ! run_compose "$old_backend" "$old_frontend" run --rm --no-deps -T \
            --interactive=false --pull never --entrypoint tar backend -C /app/pb_data -czf - . > "$partial" ||
        ! tar -tzf "$partial" >/dev/null ||
        ! mv -- "$partial" "$archive"; then
        rm -f -- "$partial"
        recover_backup_phase
        fail "PocketBase backup failed."
    fi
    if ! assert_main; then
        recover_backup_phase
        fail "SHA $revision could not be confirmed after backup."
    fi
    record_pending migration
    if ! start "$backend" "$frontend" backend ||
        ! start "$backend" "$frontend" frontend || ! health; then
        "${compose[@]}" stop frontend || :
        "${compose[@]}" stop backend || :
        fail "Candidate failed after possible migration. Keep the volume and recover using .actions-update."
    fi
elif [[ "$frontend" != "$old_frontend" ]]; then
    record_pending frontend
    if ! start "$backend" "$frontend" frontend || ! health; then
        if start "$old_backend" "$old_frontend" frontend && health; then
            rm -- .actions-update
        fi
        fail "Frontend candidate failed."
    fi
fi

if [[ -f .actions-update ]]; then
    write_state .actions-previous "$revision" "$old_backend" "$old_frontend" "$archive"
fi
write_state .actions-release "$revision" "$backend" "$frontend"
if [[ -f .actions-update ]]; then
    rm -- .actions-update
fi
printf 'Released %s\nbackend %s\nfrontend %s\n' "$revision" "$backend" "$frontend"
