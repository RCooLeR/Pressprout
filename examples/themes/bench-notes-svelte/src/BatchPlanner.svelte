<script lang="ts">
  import {untrack} from "svelte";
  import {createAmountFormatter, parseCount, scaleAmount} from "./quantities.ts";
  import type {Material, PlannerLabels} from "./types.ts";

  interface Props {
    base: number;
    materials: Material[];
    labels: PlannerLabels;
    locale: string;
  }

  let {base, materials, labels, locale}: Props = $props();
  let target = $state(untrack(() => String(base)));
  const count = $derived(parseCount(target));
  const format = $derived(createAmountFormatter(locale));
  const results = $derived(count === null ? null : materials.map(material => ({
    ...material,
    formatted: format(scaleAmount(material.amount, count, base)),
  })));

  function reset() {
    target = String(base);
  }
</script>

<section class="batch-planner" aria-labelledby="planner-title">
  <p class="planner-kicker">＋ / {labels.title}</p>
  <h2 id="planner-title">{labels.title}</h2>
  <p class="planner-intro">{labels.intro}</p>
  <label for="bench-target">{labels.target}</label>
  <div class="target-row">
    <input id="bench-target" type="text" inputmode="numeric" maxlength="4"
      autocomplete="off" bind:value={target} aria-invalid={count === null}
      aria-describedby="target-help target-status">
    <button type="button" onclick={reset}>{labels.reset}</button>
  </div>
  <p id="target-help" class="input-help">{labels.help}</p>
  <p id="target-status" class="planner-status" role="status" aria-live="polite" aria-atomic="true">
    {count === null ? labels.invalid : labels.result.replace("{0}", new Intl.NumberFormat(locale).format(count))}
  </p>
  {#if results}
    <dl class="planned-materials">
      {#each results as material}
        <div><dt>{material.name}</dt><dd><bdi>{material.formatted}</bdi> <bdi>{material.unit}</bdi></dd></div>
      {/each}
    </dl>
  {/if}
  <p class="estimate-note">{labels.estimate}</p>
</section>
