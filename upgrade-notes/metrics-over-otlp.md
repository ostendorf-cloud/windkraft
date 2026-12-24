### The server sends its metrics over OTLP when an OTLP endpoint is set

**Do:** If the environment of the server already holds `OTEL_EXPORTER_OTLP_ENDPOINT` or `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`, decide whether the metrics shall go there, and remove the variable when they shall not. Set the protocol variable to `http/protobuf` or leave it empty.
**Where:** The environment of the server, in the Helm chart `api.extraEnv`.
**Otherwise:** The server sends its metrics to that address, and does not start when the protocol is `grpc` or `http/json`.
