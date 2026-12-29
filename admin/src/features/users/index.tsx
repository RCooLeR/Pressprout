import {can, canAnyGarden} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {IntegrationKeys} from "../integration-keys/screen";
import {integrationKeyMessages} from "../integration-keys/messages";
import {GardenUsersScreen} from "./garden-users";
import {Profile} from "./profile";
import {RolesScreen} from "./roles-screen";
import {UserEdit} from "./user-edit";
import {UserNew} from "./user-new";
import {UsersList} from "./users-list";
import {usersMessages} from "./users-messages";
import type {LinkOutcome} from "./profile-linked-sign-in";

// A provider link that failed comes back to the profile with ?link=failed or ?link=taken.
const linkOutcome = (value: string | null): LinkOutcome => value === "failed" || value === "taken" ? value : "";

// Users and roles, in the WordPress users screens' layout: All users with role views, Add user,
// Edit user with the grant and its history, Roles, and every reader's own Profile. The server
// checks every capability again; visible() only keeps screens out of reach of readers who lack it.
export const usersFeature = defineDeskFeature({
  key: "users",
  screens: [
    {id: "integration-keys", module: "api-keys", personal: true, path: "integration-keys", title: deskMessage(integrationKeyMessages, "Integration keys"), visible: () => true,
      render: ({session, setDirty, setBusy, close}) => <IntegrationKeys key={`${session.site_id}/${session.user_id}`} session={session} onDirty={setDirty} onBusy={setBusy} close={close}/>},
    {id: "user-integration-keys", module: "api-keys", path: "user-integration-keys", prefix: true, title: deskMessage(integrationKeyMessages, "User integration keys"), visible: session => can(session, "users"),
      render: ({session, rest, setDirty, setBusy, close}) => <IntegrationKeys key={`${session.site_id}/${session.user_id}/${rest}`} session={session} userID={rest} onDirty={setDirty} onBusy={setBusy} close={close}/>},
    // users lists the accounts; users/<id> edits one, as articles/<id> opens an article.
    {id: "users", path: "users", prefix: true, title: deskMessage(usersMessages, "Users"), visible: session => can(session, "users"),
      render: ({rest, session, location, setDirty, setBusy, close}) => rest
        ? <UserEdit key={rest} id={rest} session={session} added={location.query.get("added") === "1"} invited={location.query.get("invited") === "1"} onDirty={setDirty} onBusy={setBusy} close={close}/>
        : <UsersList session={session} location={location} onBusy={setBusy} close={close}/>},
    {id: "garden-users", path: "users/garden", prefix: true, title: deskMessage(usersMessages, "Garden users"), visible: session => !can(session, "users") && canAnyGarden(session, "users"),
      render: ({rest, session, activeGarden, setDirty, setBusy, close}) => <GardenUsersScreen selectedUserID={rest} session={session} activeGarden={activeGarden} onDirty={setDirty} onBusy={setBusy} close={close}/>},
    {id: "user-new", path: "users/new", title: deskMessage(usersMessages, "Add user"), visible: session => can(session, "users"),
      render: ({session, setDirty, setBusy, close}) => <UserNew session={session} onDirty={setDirty} onBusy={setBusy} close={close}/>},
    {id: "user-roles", path: "users/roles", title: deskMessage(usersMessages, "Roles"), visible: session => can(session, "users"),
      render: ({session, setDirty, setBusy, close}) => <RolesScreen session={session} onDirty={setDirty} onBusy={setBusy} close={close}/>},
    {id: "profile", personal: true, path: "profile", title: deskMessage(usersMessages, "Profile"), visible: () => true,
      render: ({session, location, setDirty, setBusy, close}) => <Profile session={session} linkOutcome={linkOutcome(location.query.get("link"))}
        onDirty={setDirty} onBusy={setBusy} close={close}/>},
  ],
  menu: [
    {section: "users", screen: "integration-keys", order: 45},
    {section: "users", screen: "users", label: deskMessage(usersMessages, "All users"), order: 10},
    {section: "users", screen: "garden-users", order: 12},
    {section: "users", screen: "user-new", order: 20},
    {section: "users", screen: "user-roles", order: 30},
    {section: "users", screen: "profile", order: 40},
  ],
});
