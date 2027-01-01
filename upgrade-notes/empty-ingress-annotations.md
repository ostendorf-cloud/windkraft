### An empty annotation of one Ingress replaces the common value

**Do:** Before the upgrade, look for entries with an empty string (`""`) in `api.ingressAnnotations`, `app.ingressAnnotations`, `docs.ingressAnnotations` and `landing.ingressAnnotations`. Remove each one whose key is also in the top-level `ingressAnnotations` and should keep the common value.
**Where:** The values of the chart `windkraft`.
**Otherwise:** The Ingress of that component gets the empty value instead of the common one, also when the annotation restricts access.
