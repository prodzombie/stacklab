# Stacklab

Stacklab lets you run multiple versions of the same stack side by side. You can compare two implementations of a feature while an agent investigates a bug, each with its own database.

A snapshot records the current revision of each repository. Each experiment you create from it gets its own Jujutsu workspaces, Docker Compose project, ports and volumes.

## Try it

You'll need Go 1.25 or later, Jujutsu and Docker Compose.

The example includes two Go services and PostgreSQL.

```sh
sh example/init.sh ../stacklab-demo
go build -o ../stacklab-demo/stacklab ./cmd/stacklab
cd ../stacklab-demo
```

Take a snapshot and start two experiments.

```sh
./stacklab snapshot baseline

./stacklab create a --from baseline
./stacklab create b --from baseline

./stacklab up a
./stacklab up b
./stacklab status
```

Edit `api/query.go` in the directory printed by `create b`. Rebuild the API and compare the two implementations.

```sh
./stacklab build b api
./stacklab compare a b --scenario processing
```

Stacklab runs the same scenario ten times per experiment, alternating their order. Each run starts with fresh data and leaves your running experiments alone.

## Share an experiment

```sh
./stacklab export b -o experiment.tar.gz
```

The archive contains the images, configuration, revisions, scenarios and results. Anyone with Stacklab and a compatible Docker host can replay it without cloning the repositories.

```sh
stacklab replay experiment.tar.gz
```

## Clean up

```sh
./stacklab down a
./stacklab down b
```

This removes the containers, networks and volumes. Your workspaces and edits stay where they are.

Every command accepts `--json`.
