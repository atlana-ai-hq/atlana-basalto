# Record decisions in Basalto

When the user settles something that later work should follow (a tool, a name, a convention, a value, an approach they chose or rejected), record it once, in one line:

```sh
basalto record decision --key <what.it.sets> "<the decision, in one sentence>"
```

- `--key` names what the decision sets, in dotted words: `brand.color`, `db.engine`, `test.runner`. Reuse the same key when the user changes their mind: the newer decision replaces the older one.
- A decision belongs to the project you run the command in. Add `--global` only when the user says that it applies to every project.
- Leave `--key` out for decisions that don't set a single value.
- Record decisions only, not progress, plans or guesses. Never put secrets in the text.

Example: `basalto record decision --key brand.color "Brand color is teal (#14b8a6), not blue"`.
