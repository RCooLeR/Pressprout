import {computed, defineComponent, h, onMounted, ref, watch} from "vue";

export interface CollectionEntry {
  node: HTMLElement;
  title: string;
  text: string;
  timestamp: number | null;
  index: number;
}

export interface CollectionLabels {
  title: string;
  scope: string;
  filter: string;
  sort: string;
  original: string;
  alphabetical: string;
  newest: string;
  reset: string;
  empty: string;
  count: string;
}

// Vue owns this toolbar only. The list remains the exact native SSR nodes.
export function collectionTools(
  entries: CollectionEntry[],
  list: HTMLElement,
  locale: string,
  labels: CollectionLabels,
) {
  const collator = new Intl.Collator(locale, {
    usage: "sort",
    sensitivity: "base",
    numeric: true,
  });
  const normalize = (value: string) => value.normalize("NFKC").toLocaleLowerCase(locale);

  return defineComponent({
    name: "AtlasCollectionTools",
    setup() {
      const query = ref("");
      const order = ref("original");
      const selected = computed(() => {
        const needle = normalize(query.value.trim());
        const filtered = entries.filter(entry => normalize(entry.text).includes(needle));

        return filtered.sort((left, right) => {
          if (order.value === "title") {
            return collator.compare(left.title, right.title) || left.index - right.index;
          }
          if (order.value === "newest") {
            if (left.timestamp === null) {
              return right.timestamp === null ? left.index - right.index : 1;
            }
            if (right.timestamp === null) {
              return -1;
            }
            return right.timestamp - left.timestamp || left.index - right.index;
          }
          return left.index - right.index;
        });
      });

      const apply = () => {
        const visible = new Set(selected.value);
        for (const entry of entries) {
          entry.node.hidden = !visible.has(entry);
        }
        // Keep unmatched nodes, including their original links, for reset.
        for (const entry of [
          ...selected.value,
          ...entries.filter(entry => !visible.has(entry)),
        ]) {
          list.append(entry.node);
        }
      };
      watch(selected, apply);
      onMounted(apply);

      const reset = () => {
        query.value = "";
        order.value = "original";
      };

      return () => h("section", {class: "atlas-tools", "aria-label": labels.title}, [
        h("div", {class: "atlas-tools__heading"}, [
          h("h2", labels.title),
          h("p", {id: "atlas-scope"}, labels.scope),
        ]),
        h("div", {class: "atlas-tools__fields"}, [
          h("label", [
            h("span", labels.filter),
            h("input", {
              type: "search",
              maxlength: 160,
              value: query.value,
              "aria-describedby": "atlas-scope",
              onInput: (event: Event) => {
                query.value = (event.target as HTMLInputElement).value;
              },
            }),
          ]),
          h("label", [
            h("span", labels.sort),
            h("select", {
              value: order.value,
              onChange: (event: Event) => {
                order.value = (event.target as HTMLSelectElement).value;
              },
            }, [
              h("option", {value: "original"}, labels.original),
              h("option", {value: "title"}, labels.alphabetical),
              h("option", {value: "newest"}, labels.newest),
            ]),
          ]),
          h("button", {type: "button", onClick: reset}, labels.reset),
        ]),
        h("p", {
          class: "atlas-tools__status",
          role: "status",
          "aria-live": "polite",
          "aria-atomic": "true",
        }, labels.count
          .replace("{0}", String(selected.value.length))
          .replace("{1}", String(entries.length))),
        selected.value.length === 0
          ? h("p", {class: "atlas-tools__empty"}, labels.empty)
          : null,
      ]);
    },
  });
}
