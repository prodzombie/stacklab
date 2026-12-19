set -eu

target=${1:?usage: sh example/init.sh NEW_DIRECTORY}
source_dir=$(dirname "$0")
mkdir "$target"
cp "$source_dir/stacklab.yaml" "$source_dir/compose.yaml" "$target/"
for service in api worker
do
    cp -R "$source_dir/$service" "$target/$service"
    jj git init --colocate "$target/$service"
done
