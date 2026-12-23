### The outcome `duplicate` closes a task as a repeat of another one

**Do:** If an agent step of your own workflow has an outcome `duplicate` that leads to `canceled` and means something else, rename the outcome.
**Where:** Workflows, your workflow, Edit workflow.
**Otherwise:** The agent of the step must name the original task, the task closes as its duplicate, and a run without the original fails.
