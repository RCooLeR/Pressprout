// The garden of the item on screen. An item takes its terms, sections and files only from its own
// garden (or from what is shared with every garden), so the lists that offer them ask for that garden.
// Without a provider a list is not about one item and reads what the server offers by default.
import {createContext, createElement, useContext, type ReactNode} from "react";

const ItemGardenContext = createContext("");

export function ItemGardenProvider({gardenID, children}: {gardenID?: string; children: ReactNode}) {
  return createElement(ItemGardenContext.Provider, {value: gardenID ?? ""}, children);
}

/** The garden ID of the item on screen, or "" outside an item. */
export function useItemGarden(): string {
  return useContext(ItemGardenContext);
}
