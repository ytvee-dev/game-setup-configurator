#!/usr/bin/env bash
set -euo pipefail

component=${1:?pass frontend or backend}
case "$component" in
    frontend|backend) ;;
    *) exit 2 ;;
esac
revision=$(git rev-parse --verify "${2:?pass a commit}^{commit}")
source_tree=$(git rev-parse "$revision:$component")
build_tree=$(git rev-parse "$revision:deploy/$component")
driver=$(git rev-parse "$revision:deploy/build.sh")
image="gsc-$component:$source_tree-$build_tree-$driver"

if [[ ${3:-} == --image-name ]]; then
    printf '%s\n' "$image"
    exit
fi

if ! docker image inspect "$image" >/dev/null 2>&1; then
    context=$(mktemp -d)
    trap 'rm -rf -- "$context"' EXIT
    git archive "$revision" "$component" "deploy/$component" | tar -xf - -C "$context"
    docker build --platform linux/amd64 --tag "$image" \
        --label "gsc.source=$source_tree" --label "gsc.recipe=$build_tree" --label "gsc.driver=$driver" \
        --file "$context/deploy/$component/Dockerfile" "$context"
fi

actual=$(docker image inspect --format '{{index .Config.Labels "gsc.source"}} {{index .Config.Labels "gsc.recipe"}} {{index .Config.Labels "gsc.driver"}}' "$image")
[[ "$actual" == "$source_tree $build_tree $driver" ]]
