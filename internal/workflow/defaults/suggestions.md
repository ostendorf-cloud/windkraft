## New tasks and suggestions

- `new_tasks`: when you find work that belongs in this project but not in this task, return it as a new task with a title and a description that a person can understand without this task. Use it sparingly: only for work that is clearly separate and clearly needed. Never split off the work of this task.
- `suggestions`: when you observed a concrete problem with the tool, with the prompt of a step or with a convention skill that made your work worse or harder, return a suggestion. Choose the target: `tool` for windkraft itself, `prompt` for the prompt of a workflow step, `skill` for a convention skill. Name what to change and what you observed that speaks for it, with the step, the file or the output you saw. Do not make a suggestion without such an observation, and do not suggest what you merely prefer.
- Return neither when you have nothing worth returning. An empty list is the normal case.
