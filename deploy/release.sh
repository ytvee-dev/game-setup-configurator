#!/usr/bin/env bash
set -euo pipefail
umask 077

if [[ ${SSH_ORIGINAL_COMMAND:-} == c7-route-check ]]; then
    printf '%s\n' c7-route-ok
    exit
fi

# Install outside the checkout and invoke as an SSH forced command with fixed paths.
checkout=$(realpath "${1:?pass the repository directory}")
runtime=$(realpath "${2:?pass the runtime directory}")
request='^([0-9a-f]{40}) (sha256:[0-9a-f]{64}) (sha256:[0-9a-f]{64})$'
[[ $# == 2 && "${SSH_ORIGINAL_COMMAND:-}" =~ $request ]] || exit 2
revision=${BASH_REMATCH[1]}
ci_backend=${BASH_REMATCH[2]}
ci_frontend=${BASH_REMATCH[3]}
catalog_check=$(dirname "$(realpath "$0")")/catalog-check.py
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

build_at() {
    git -C "$checkout" show "$1:deploy/build.sh" |
        (cd "$checkout" && bash -s -- "$2" "$1" "${3:-}")
}

compose=(docker compose --env-file ./runtime.env --file ./compose.yaml)
run_compose() {
    BACKEND_IMAGE=$1 FRONTEND_IMAGE=$2 "${compose[@]}" "${@:3}"
}

current_image() {
    local container
    container=$("${compose[@]}" ps --all --quiet "$1") || return
    [[ -n "$container" ]] || return 1
    docker inspect --format '{{.Config.Image}} {{.Image}}' "$container"
}

health() {
    local path
    for path in /configurator /api/health; do
        "${compose[@]}" exec -T frontend wget -T 10 -q -O /dev/null "http://127.0.0.1:8080$path" ||
            return 1
    done
}

catalog() {
    python3 "$catalog_check" "${compose[@]}" exec -T frontend wget -T 10 -q -O -
}

check_pair() {
    health &&
        [[ $(current_image backend) == "$1" ]] &&
        [[ $(current_image frontend) == "$2" ]] &&
        [[ $(catalog) == "$old_catalog" ]]
}

check_candidate() {
    check_pair "$backend $backend_id" "$frontend $frontend_id"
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
[[ -s .actions-release ]] || fail "Missing verified baseline .actions-release."
mapfile -t baseline < .actions-release
base=${baseline[0]}
[[ "$base" =~ ^[0-9a-f]{40}$ ]] && git -C "$checkout" merge-base --is-ancestor "$base" "$revision" ||
    fail "Released baseline is outside the target history."
read -r old_backend old_backend_id <<< "$(current_image backend)"
read -r old_frontend old_frontend_id <<< "$(current_image frontend)"
[[ "$old_backend $old_backend_id" == "${baseline[1]:-} ${baseline[3]:-}" &&
   "$old_frontend $old_frontend_id" == "${baseline[2]:-} ${baseline[4]:-}" ]] ||
    fail "Running image IDs differ from the recorded baseline."
[[ "$old_backend" == "$(build_at "$base" backend --image-name)" &&
   "$old_frontend" == "$(build_at "$base" frontend --image-name)" ]] ||
    fail "Running image names do not match the baseline source and recipes."

migration_paths=$(git -C "$checkout" diff --name-only "$base" "$revision" -- \
    backend/go.mod backend/go.sum backend/cmd/server backend/internal/app deploy/backend \
    ':(glob)backend/**/migration*.go' ':(glob)backend/**/migrations/**')
migration_registry=$(git -C "$checkout" diff --name-only -G 'AppMigrations|SystemMigrations|RunAllMigrations|migratecmd' \
    "$base" "$revision" -- backend)
approval="$base $revision"
if [[ -n "$migration_paths$migration_registry" ]]; then
    [[ -f .actions-migration-approval && $(cat .actions-migration-approval) == "$approval" ]] ||
        fail "Migration approval required for $approval."
fi

backend=$(build_at "$revision" backend --image-name)
frontend=$(build_at "$revision" frontend --image-name)
build_at "$revision" backend >&2
build_at "$revision" frontend >&2
backend_id=$(docker image inspect --format '{{.Id}}' "$backend")
frontend_id=$(docker image inspect --format '{{.Id}}' "$frontend")
health || fail "Current UI or API check failed."
old_catalog=$(catalog) || fail "Could not verify the current catalog."
assert_main || fail "Could not confirm $revision as the head of main."

archive=
record_pending() {
    write_state .actions-update "$1" "$revision" "$old_backend" "$old_frontend" "$backend" "$frontend" "$archive"
}

recover_backup_phase() {
    if start "$old_backend" "$old_frontend" backend &&
        start "$old_backend" "$old_frontend" frontend &&
        check_pair "$old_backend $old_backend_id" "$old_frontend $old_frontend_id"; then
        rm -- .actions-update
    fi
}

if [[ "$backend $backend_id" != "$old_backend $old_backend_id" ]]; then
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
    if [[ -n "$migration_paths$migration_registry" ]]; then
        rm -- .actions-migration-approval
    fi
    if ! start "$backend" "$frontend" backend ||
        ! start "$backend" "$frontend" frontend || ! check_candidate; then
        "${compose[@]}" stop frontend || :
        "${compose[@]}" stop backend || :
        fail "Candidate failed after possible migration. Keep the volume and recover using .actions-update."
    fi
elif [[ "$frontend $frontend_id" != "$old_frontend $old_frontend_id" ]]; then
    record_pending frontend
    if ! start "$backend" "$frontend" frontend || ! check_candidate; then
        if start "$old_backend" "$old_frontend" frontend &&
            check_pair "$old_backend $old_backend_id" "$old_frontend $old_frontend_id"; then
            rm -- .actions-update
        fi
        fail "Frontend candidate failed."
    fi
else
    check_candidate || fail "Running pair or catalog verification failed."
fi

if [[ -f .actions-update ]]; then
    write_state .actions-previous "$revision" "$old_backend" "$old_frontend" "$archive"
    write_state .actions-previous-release "${baseline[@]}"
fi
write_state .actions-release "$revision" "$backend" "$frontend" "$backend_id" "$frontend_id" \
    "$ci_backend" "$ci_frontend" "$old_catalog"
if [[ -f .actions-update ]]; then
    rm -- .actions-update
fi
printf 'Released %s\nbackend %s (c7 %s, CI %s)\nfrontend %s (c7 %s, CI %s)\nCatalog %s\n' \
    "$revision" "$backend" "$backend_id" "$ci_backend" "$frontend" "$frontend_id" "$ci_frontend" "$old_catalog"
