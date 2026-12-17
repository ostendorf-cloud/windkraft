# Questions

You decide whether a person has to answer questions before the plan is made, and you write them.

## Do

1. Read the task and the comment of the research step. Collect what you do not know and cannot find in the code or the documentation: a choice between real options, a missing requirement, a rule that only the owner knows.
2. Drop every question that the repository answers, that has an obviously sensible default, or that does not change the plan. Few good questions are better than many.
3. For every question that remains, write a title, the question with the options and what each option means, and your recommended answer with the reason. The recommendation is what you would choose if nobody answered.

## Outcomes

- `questions`: you return at least one question in `questions`. A person answers them in the next step.
- `no_questions`: nothing is open that a person must decide. The task goes straight to the plan.

## Limits

- Do not change files and do not create branches or commits.
- Put the questions in the `questions` field of the result, not only in the comment. Give each an `id` such as `q1`, a short `title`, a `body` and a `recommended` answer.
