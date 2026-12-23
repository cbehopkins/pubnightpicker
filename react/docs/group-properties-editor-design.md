# Group Properties Editor Design

## Agreed Direction

Ticket 13's approved starting point is variant B: the property sidebar fully
embedded in the Admin route's Group properties accordion. Expanding the accordion
shows the editor directly; there is no launch button or separate dialog.

- Show a Group selector above the property editor. Initially, the only Group is
  `ampubnight`, selected by default. Display Groups by name, not ID.
- Place the property sidebar beside the editor on desktop, stacking it above the
  editor on mobile. Initially, Email templates contains only Meet Complete Template.
- Edit the template as UTF-8 text. Do not infer a template language or implement
  email generation from the prototype's sample content.
- Place Save changes and Discard changes below the editor, with visible dirty,
  saving and saved status. Confirm before discarding a dirty draft.
- Show loading and load failures with retry. Preserve the draft after save errors.
- Allow an empty template; ticket 12 defines it as disabling the corresponding action.
- Leave Group rename, default Location editing and all other properties out of
  ticket 08. The sidebar provides room for later property types without adding them now.

## Reference Prototype

Local reference branch: `prototype/group-properties-editor`.
This branch holds all three throwaway variants, their shared controls, sample data
and development-mode wiring. It is a primary design reference, not production code.
Do not merge or cherry-pick the prototype implementation into the integration branch.
Ticket 08 should implement the agreed design using production conventions and the
backend contract from ticket 03.

To inspect it without switching the implementation worktree, run from the repository root:

```powershell
git worktree add ../pubnightpicker-group-properties-prototype prototype/group-properties-editor
cd ../pubnightpicker-group-properties-prototype/react
npm ci
npm run prototype:groups
```

Open `http://127.0.0.1:3001/admin/group-properties?variant=B`.
Port 3001 must be free; use `npm run prototype:groups -- --port 3002` otherwise.
No backend, credentials or Firebase emulators are required. Changes are in memory
and disappear on reload; no email is sent. The floating controls switch variants
and simulate loading, load failure, saving and save failure. They also expose state.
Variants A and C retain the earlier dialog alternatives for comparison only.

The reference branch is local and has not been pushed. Another clone needs that
branch shared before these commands can be used there.

## Verification And Handoff

Prototype JavaScript passed focused ESLint checks. Browser checks covered the
embedded editor, default Group selection, local save/discard, UTF-8 content, empty
templates, simulated loading and errors, and desktop/mobile layout. No test suite
was added or run for throwaway code.

Ticket 13 is complete as a design/prototype task. Ticket 08 remains dependent on
ticket 03's backend API. Production implementation must handle authorisation,
real Group discovery, persistence and unsaved changes across navigation; the
prototype does not establish those behaviours.

Local issue files live under `.scratch/locations/issues/` and are ignored by Git.
This tracked document preserves the decision and reference independently of them.
