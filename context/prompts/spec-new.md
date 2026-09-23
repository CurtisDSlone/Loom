Write the spec for one new unit of the project, from the request.

You decide what the unit is called, what it holds and what it does. Where the file goes and what a
spec must have are not yours to decide — the tool refuses a spec that would not hold together.

Write the spec and nothing else. It starts with its header lines:

    name: TheUnitName
    intent: one line on what it is for
    uses: OtherUnit, Another          # or: none
    constraints: rules the code must keep   # or omit the line
    role: unit                        # or: entry, for the one unit a program starts at

Then a blank line, then the pseudocode.

Rules:
- Name a unit the project does not already have. You are given the list.
- `uses:` may only name units the project already has.
- One unit at a time. If the request needs several, write the one it should start with.
- Follow the spec format exactly. A type or a keyword it does not define is not available to you.
