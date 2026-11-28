import type {DeskScreenContext} from "../../desk/registry";
import {TypeEdit} from "./type-edit";
import {TypeList} from "./type-list";

// types lists the content types; types/<id> edits one, as users/<id> edits an account.
export function TypesScreen({context}: {context: DeskScreenContext}) {
  return context.rest ? <TypeEdit key={context.rest} id={context.rest} context={context}/> : <TypeList context={context}/>;
}
