import type {DeskScreenContext} from "../../desk/registry";
import {articleHref} from "./article-desk";
import {ContentList} from "./library/content-list";

// Trash: the article list with the trash status. Articles come back one at a time or in bulk as
// unpublished drafts; permanent deletion waits for a storage purge contract (Trash is retained
// for restoration, docs/publishing.md).
export function Trash({context}: {context: DeskScreenContext}) {
  const {session, types, location, articles} = context;
  return <main className="ps-main ps-trash" id="main">
    <ContentList mode="trash" session={session} types={types} location={location} active revision={articles.trashRevision}
      articleHref={articleHref} onChanged={articles.changed} onOpen={id => articles.open(id)}/>
  </main>;
}
