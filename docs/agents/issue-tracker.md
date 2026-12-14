# GitHub Issues

Publish specs and tickets as issues in `autobrr/blabbrr`. Before creating an issue, check `gh repo view --json nameWithOwner`. If the target differs, confirm it with the maintainer first.

**PRs as a request surface: no.**

## Work with issues

- Create an issue with `gh issue create --title "..." --body-file -`. Supply multiline text with a heredoc.
- Fetch a ticket with `gh issue view <n> --json number,title,state,body,labels,comments`.
- List open tickets with `gh issue list --state open --json number,title,body,labels,comments`. Filter with `--label` as needed.
- Comment with `gh issue comment <n> --body "..."`. Change labels with `gh issue edit <n> --add-label "..."` or `--remove-label "..."`.
- Link a child with `gh issue create --parent <parent>` or `gh issue edit <parent> --add-sub-issue <child>`. If unavailable, list the child in the parent and put `Part of #<parent>` at the top of the child.
- Record blockers with `gh issue edit <child> --add-blocked-by <blocker>`. Check the open count with `gh api repos/autobrr/blabbrr/issues/<child> --jq .issue_dependencies_summary.blocked_by`. If dependencies are unavailable, write `Blocked by: #<n>` at the top of the child and check each blocker. Work can start when all blockers are closed.
- Before closing a parent, run `gh api --paginate repos/autobrr/blabbrr/issues/<n>/sub_issues --jq '.[] | select(.state == "open") | .html_url'`. Check any task list too. Keep the parent open if any child is open or the check fails.
- Post the explanation first, then run `gh issue close <n>`.

## Wayfinder

Use a `wayfinder:map` issue for notes, decisions and open questions. Link tickets as children and label each `wayfinder:research`, `wayfinder:prototype`, `wayfinder:grilling` or `wayfinder:task`.

Choose the first open, unassigned child in map order with no open blockers. Claim it with `gh issue edit <n> --add-assignee @me` before other writes. Comment with the answer, close the ticket and add a summary and link to the map’s decisions.
