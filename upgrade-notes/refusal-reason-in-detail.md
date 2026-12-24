### The reason of a refusal is in `detail`

**Do:** In a script that reads why the API refused something from `title`, read `detail`. Keep checking `code` to tell refusals apart.
**Where:** Your own scripts and programs that call the API.
**Otherwise:** They get a fixed text such as "The request conflicts with the current state" in place of the reason.
