# Workflow Failure Lab · Design revision 1

Proposed for approval before interface implementation.

## Reading a failure

Start with the claim that needs testing. Can a retry reduce available
stock twice? Place the engine decision beside the business result,
then let the reader follow each change back to its recorded source.
The design uses a ruled logbook with a fixed evidence margin. No mark
in the navigation, decorative diagram, dashboard grid or shadow.

[Temporal's failed activity timeline](https://learn.temporal.io/getting_started/typescript/hello_world_in_typescript/)
keeps failures in context. [Step Functions](https://docs.aws.amazon.com/step-functions/latest/dg/concepts-view-execution-details.html)
links selection and state detail. [Chaos Mesh](https://chaos-mesh.org/docs/run-a-chaos-experiment/)
separates experiments from their actions. Borrow those interactions.
Keep our three evidence sources, expectations and recorded demo distinct.
No third-party artwork, fonts, logos or screenshots ship.

## Visual specification

| Token | Value | Use |
|---|---|---|
| paper | #FFFFFF | work surface |
| rail | #F4F6F5 | headers, alternate surface |
| ink | #192321 | text and strong rules |
| secondary | #4C5B57 | secondary text, timestamps |
| rule | #CFD7D4 | decorative separators |
| edge | #788681 | control boundaries |
| accent | #006451 | active links, focus and primary action |
| pressed | #004D3F | primary hover and active |
| selection | #E1F2EC | selected row with accent edge |
| error | #982F26 | violations and errors only |

Use white on accent. Each state has a text label. Use system-ui
400/600, ui-monospace/SFMono-Regular/Consolas for values, IDs and code.
Tabular figures throughout. Size/line height in px equivalent, using rem
for type. Metadata 12/18, table 13/20, controls 14/20, prose 16/24,
section 18/24, view 24/32, site headline clamp 32–52 with 1.1 leading.
Prose max 66ch. Spacing 4, 8, 12, 16, 24, 32, 48. Flat 1px rules,
square pane corners, 4px control radius, 32px control height, 36px
table rows, 44px touch controls. One filled primary action per context.
Instant changes except optional 150ms ease-out hover, disabled under
reduced motion. No animated loading or artificial pauses.

## Local navigation and layout

Full-width 52px header with plain product name and text links.
Experiments opens the existing scenario library and editor. Inspector
opens a selected run. Compare, Recordings and Qualification are peers.
Preserve the active item in the URL where possible. Keep unsaved edits
on validation errors and guard navigation away from a changed draft.

    Experiments   Inspector   Compare   Recordings   Qualification
    ──────────────────────────────────────────────────────────────
    Scenario list    Name / workers / input          Save    Run
    Import JSON      Ordered steps · action · target · value
    New scenario     Key / policy / duration / timeout / retries
    Open example     Profile → step → attempt → fault / delay
                     Business assertions → expected values

Desktop ≥1100px uses 24px outer gutters and a 240px scenario rail.
The inspector gives the trace remaining width beside a 320–400px
evidence margin. Use shared horizontal rules to align related facts.

    Reservation retry    Workflow succeeded    Business violated
    Virtual ms   Engine          Worker          Target   │ Evidence
    Filter …     Previous / Next                         │
      0          lease           #1 starts                │ Step / key
     25                          #1 crash       commit 1  │ Token / lease
    100          timeout                                  │ Payload / result
    120          retry           #2 starts                │ Related events
    145          ack             #2 response    commit 2  │ Receipt links
    ──────────────────────────────────────────────────────┴──────────
    Assertion / expected / actual / jump to witness

This sketch groups events for brevity. Render ordered selectable rows,
one per event or receipt, with a virtual millisecond ruler and labeled
engine, worker and target lanes. Use ordinal spacing so same-time
events remain readable. Preserve recorded order, place each receipt
before its first referencing event and retain unobserved commits.
Label derived lease deadlines separately from observed expiry. Show
worker number, step status, attempt, retry and stale rejection. Display
wall time separately. Filter by text or source, navigate matching rows,
and reveal full evidence with source sequence, raw JSON and related
links. Never infer acknowledgment from a receipt. Show absent evidence
as missing, with no invented event for historical recordings.

    Compare          Baseline [run]            Candidate [run]
    Setting          previous                  changed
    Outcome          workflow / business       workflow / business
    Step             attempts / commits        attempts / commits
    First difference left evidence             right evidence
    Key              receipt → result          receipt → result

    Recordings       Start / scenario / state / virtual ms / attempts
    Import           Inspect / export / replay → verified or mismatch
                     Schema + engine · incomplete → inspection only

    Qualification    Definition / baseline / faults / expectations
    Import / export  Run suite → identifier and verdict
    Case             Expected / workflow / business / qualification
    Selected case    Failed rule → observed evidence

Compare pinned inputs separately from the first behavioral change.
A recording comparison does not grant replay verification. Keep
qualification expectations visible even when a failure is expected.

## Responsive and accessible behavior

At 760–1099px place evidence below the trace. Below 760px wrap
navigation, stack form fields, put evidence next to the selected row
or use a focusable jump link and return action. Collapse lanes into
time, source and event. Stack labeled comparison pairs. Confine wide
code and true two-dimensional tables to named scroll regions.
Test at 320, 390 and 1440 CSS px and 200% zoom. No body overflow.

Use native links, buttons, labels, headings, table headers, disclosure
and a skip link. Tab follows reading order. Enter/Space activates
buttons. Previous/Next work by keyboard. Escape dismisses dialogs and
returns focus. Mark current route and selection programmatically.
Use a visible 2px accent outline with 2px offset. Target WCAG 2.2 AA
with 4.5:1 body text and 3:1 meaningful boundaries. Check keyboard
operation, contrast, reflow, accessible names and live announcements.

Empty library offers example, import and creation. Empty inspector
links to experiments. Missing comparison side prompts selection.
Report actual work in a polite status region and disable duplicate
submissions while pending. Use alerts and linked field errors on
failure. Retain input and a retry path. Distinguish incompatible,
divergent and incomplete recordings.

## Public site and recorded investigation

    Overview    Interactive Demo    Documentation    GitHub
    Test workflows under failure.         Try demo   Install
    Short scope statement
    Full-width screenshot from the final local inspector
    Configure → inject → verify    Install / checksums / limitations

    Recorded demo     Fault [select]    Policy [select]     Reset
    Baseline input and retry settings    Workflow / business
    Trace → receipt → missing ack → retry  │ Selected evidence
    Compare policies → first divergence, counters, assertions

Use the same type, palette and rules with more space around the
headline. Link docs and releases directly. Publish under the project
path with relative assets and a real demo directory. Ship synthetic,
replay-verified native recordings only. Label playback permanently.
Change selections locally, reset to the documented initial example,
and make no requests to the user's loopback app or external services.
