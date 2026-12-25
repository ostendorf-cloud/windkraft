### The metric of the waiting time for a person leaves out the orchestrator

**Do:** Check the thresholds of dashboards and alert rules that use `windkraft_person_wait_seconds`.
**Where:** Your Prometheus and Grafana.
**Otherwise:** Where an orchestrator answers requests, the values are lower than before and a request it answers alone is not counted.
