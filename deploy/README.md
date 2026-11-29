# Deployment examples

`k8s/` holds plain Kubernetes manifests (apply with `kubectl apply -k deploy/k8s`).
They are an *example*: images are expected as `retail-pos/<service>:latest`
(build them with `docker build --build-arg SERVICE=<name> -t retail-pos/<name> .`
and `docker build -t retail-pos/web web/`), Postgres is a single-replica
StatefulSet, and the password in `10-postgres.yaml` is a placeholder. For a real
environment, use a managed database, a proper Secret store and pinned image tags.
