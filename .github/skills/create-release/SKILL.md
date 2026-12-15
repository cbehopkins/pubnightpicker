---
name: create-release
description: 'Create a PubNightPicker production release using an annotated full, frontend, or Last Orders tag. Use when asked to create, tag, or push a release.'
argument-hint: '[full|frontend|last-orders]'
---

# Create a release

Pushing a release tag triggers a production deployment. Follow the repository's Production Releases section in `README.md` for current requirements and deployment effects.

## Gather suggestions

1. Inspect the worktree and current branch, then fetch `origin` main and tags without forcing updates. If fetching fails, stop and report why; do not suggest a release from stale remote information.
2. Inspect existing local and remote release tags and recent commits on `origin/main`. Suggest values for each parameter:
   - **Release type:** full (`release-v`), frontend (`frontend-v`), or Last Orders backend (`last_orders-v`). Use the user's request when clear; otherwise suggest a type based on changes since the relevant release and explain any uncertainty.
   - **Version:** compare valid `X.Y.Z` versions numerically across all three tag families, locally and remotely, and use the highest as the shared baseline. Suggest the next patch version, or a larger increment when the changes warrant it (for example, the next minor version for a potentially breaking pre-1.0 change). Explain the suggestion. If no valid release tags exist, ask for a starting version. If the user overrides the suggestion with a version at or below the baseline, flag it and ask for explicit confirmation.
   - **Commit:** suggest the fetched `origin/main` tip, showing its short SHA and subject. Resolve any alternative to a full commit SHA.
   - **Annotation:** suggest a concise description based on the changes included since the preceding tag of that type. Do not invent changes; ask for wording if the comparison is unavailable.
   - **Remote:** suggest `origin` and identify its destination without exposing credentials.
   - **Push:** suggest pushing the tag after creation, noting the deployment triggered by the chosen type.
3. Present every suggestion and let the user confirm or override each one. An explicit overall confirmation of all displayed values is sufficient; do not treat silence or a default option as confirmation. When an override changes another suggestion, recalculate and confirm the affected values.

## Verify and confirm

1. Validate the version as three non-negative integers with no leading zeroes, prerelease suffix or build metadata. Construct the exact tag from the selected type and version. Check that the tag does not exist locally or on the selected remote; never move, overwrite, or reuse a tag.
2. Confirm the selected commit is an ancestor of the freshly fetched `origin/main` and that all required PR/main checks for that exact SHA have passed. Inspect the available GitHub check and status information, including required checks where accessible. If required checks cannot be established or have not passed, stop and explain the blocker; do not tag an unverified commit. A dirty worktree does not become part of the tag: mention it when present.
3. Show the final tag, full commit SHA, annotation, remote destination, push decision, and deployment consequences. Ask for explicit approval to create the annotated tag and, if selected, push it. Stop if approval is not given.

## Create and report

1. Immediately before tagging, recheck that the local and remote tag do not exist. Create an annotated tag at the approved full SHA with the approved annotation. Pass the annotation safely as a single argument.
2. If pushing was approved, push only that exact tag to the approved remote. Do not force push. If the push fails, report that the local tag remains and provide the error; do not delete or replace it automatically.
3. Report the tag, commit, annotation, and whether it was pushed. When pushed, include the appropriate GitHub Actions workflow link or a command to inspect its status; do not claim deployment succeeded without checking it.
