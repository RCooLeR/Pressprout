import {mount} from "svelte";
import BatchPlanner from "./BatchPlanner.svelte";
import {parseAmount, parseCount} from "./quantities.ts";
import type {Material, PlannerLabels} from "./types.ts";

const source = document.querySelector<HTMLElement>("[data-bench-materials]");
const target = document.querySelector<HTMLElement>("[data-bench-planner]");
const baseField = document.querySelector<HTMLElement>("[data-bench-base]");

if (source && target && baseField && !target.dataset.ready) {
  const base = baseField.dataset.kind === "integer" && baseField.dataset.state === "scalar"
    ? parseCount(baseField.dataset.value ?? "")
    : null;
  const rows = Array.from(source.querySelectorAll<HTMLTableRowElement>("tbody > tr"));
  const materials: Material[] = [];

  if (base !== null && rows.length > 0 && rows.length <= 32) {
    for (const row of rows) {
      if (row.dataset.benchLayout !== "repeater") {
        break;
      }
      const name = row.querySelector<HTMLElement>("[data-bench-name]");
      const amount = row.querySelector<HTMLElement>("[data-bench-amount]");
      const unit = row.querySelector<HTMLElement>("[data-bench-unit]");
      if (
        name?.dataset.kind !== "text" ||
        name.dataset.state !== "scalar" ||
        name.dataset.rich !== "false" ||
        amount?.dataset.kind !== "decimal" ||
        amount.dataset.state !== "scalar" ||
        unit?.dataset.kind !== "text" ||
        unit.dataset.state !== "scalar" ||
        unit.dataset.rich !== "false"
      ) {
        break;
      }
      const label = (name.textContent ?? "").trim();
      const unitLabel = (unit.textContent ?? "").trim();
      const quantity = parseAmount(amount.dataset.value ?? "");
      if (!label || label.length > 120 || !unitLabel || unitLabel.length > 24 || quantity === null) {
        break;
      }
      materials.push({name: label, amount: quantity, unit: unitLabel});
    }

    const keys: (keyof PlannerLabels)[] = [
      "title",
      "intro",
      "target",
      "help",
      "reset",
      "result",
      "invalid",
      "estimate",
    ];
    const labels = Object.fromEntries(
      keys.map(key => [key, target.dataset[key] ?? ""]),
    ) as unknown as PlannerLabels;
    if (
      materials.length === rows.length &&
      keys.every(key => labels[key].length > 0 && labels[key].length <= 300)
    ) {
      mount(BatchPlanner, {
        target,
        props: {
          base,
          materials,
          labels,
          locale: document.documentElement.lang || "en",
        },
      });
      target.dataset.ready = "true";
    }
  }
}
