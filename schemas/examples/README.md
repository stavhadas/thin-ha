# Contract fixtures

Used by the contract tests ([docs/contracts.md §6](../../docs/contracts.md#6-contract-testing)).

- Every file in `valid/` **must** validate against its schema.
- Every file in `invalid/` **must fail** validation against its schema.
- The schema is chosen from the file name prefix: `automation-` → `automation.v1.json`, `scene-` → `scene.v1.json`, `helper-` → `helper.v1.json`, `link-` → `link.v1.json`.

| Invalid fixture | Why it must fail |
|---|---|
| `automation-no-triggers` | `triggers` needs at least one item |
| `automation-bad-duration` | `"5 minutes"` is not a duration (`5m`) |
| `automation-brightness-out-of-range` | `brightness_pct` is 0–100 |
| `automation-rgb-and-color-temp` | `rgb` and `color_temp_kelvin` cannot both be set |
| `automation-command-on-sensor` | `sensor`, `binary_sensor` and `event` entities take no commands |
| `automation-switch-with-params` | `switch` commands take no parameters |
| `automation-unknown-field` | Unknown field `weekday` (typo for `weekdays`); documents are strict |
| `automation-template-string` | No template language (AC-06); `at` must be `HH:MM` |
| `automation-numeric-without-threshold` | `numeric` needs `above` and/or `below` |
| `scene-empty` | A scene needs at least one target |
| `scene-fan-mode-not-a-name` | A fan mode is a lowercase name such as `high`, not a label |
| `helper-bad-slug` | Slugs are `[a-z0-9_]` |
| `helper-timer-no-duration` | Timers need `default_duration` |
| `link-one-member` | A link needs two members: two devices, or a device and a button |
| `link-sensor-member` | Only `light`, `switch` and `toggle` entities can be linked |
| `link-button-not-event` | A button must be an `event` entity |
