import {can} from "./api";
import {
  Component,
  createContext,
  useCallback,
  useContext,
  useEffect,
  useId,
  useMemo,
  useReducer,
  useRef,
  useState,
} from "react";
import type { ErrorInfo, ReactNode } from "react";
import type { AdminViewProps, AdminWidgetInput, DeskOptions, ExtensionDefinition, ViewDefinition } from "./sdk-public";
import {
  extensionMenu,
  ExtensionProblem,
  labelFor,
  packageEqual,
  ScopedDrafts,
  validateOptions,
  viewPath,
} from "./admin-extension-state";
import type { UIState } from "./admin-extension-state";
import { loadUIState, viewClient } from "./admin-extension-client";
import { useDeskLanguage, useMessages } from "./desk-language";
import { extensionMessages } from "./admin-extension-messages";
import type { Session } from "./api";
import type { DeskFeature, DeskScreenContext } from "./desk/registry";

interface Runtime {
  options: DeskOptions;
  manifest: ReturnType<typeof validateOptions>;
  drafts: ScopedDrafts;
}
const RuntimeContext = createContext<Runtime | null>(null);
const AccessContext = createContext({ read: false, write: false, busy: false });
export function ExtensionProvider({ options, children }: { options: DeskOptions; children: ReactNode }) {
  const runtime = useMemo(() => ({
    options: {
      ...options,
      widgets: Object.freeze(
        Object.fromEntries(
          Object.entries(options.widgets ?? {}).map(([id, widget]) => [id, Object.freeze({ ...widget })]),
        ),
      ),
      views: Object.freeze({ ...options.views }),
    },
    manifest: validateOptions(options),
    drafts: new ScopedDrafts(),
  }), [
    options,
  ]);
  useEffect(() => {
    const warn = (event: BeforeUnloadEvent) => {
      if (runtime.drafts.anyDirty()) event.preventDefault();
    };
    window.addEventListener("beforeunload", warn);
    return () => {
      window.removeEventListener("beforeunload", warn);
      runtime.drafts.dispose();
    };
  }, [runtime]);
  return <RuntimeContext.Provider value={runtime}>{children}</RuntimeContext.Provider>;
}

class ExtensionBoundary
  extends Component<{ children: ReactNode; fallback: ReactNode; release?: () => void }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  componentDidCatch(_error: Error, _info: ErrorInfo) {
    this.props.release?.();
  }
  render() {
    return this.state.failed ? this.props.fallback : this.props.children;
  }
}
function direction(locale: string): "ltr" | "rtl" {
  return ["Arab", "Hebr"].includes(new Intl.Locale(locale).maximize().script ?? "") ? "rtl" : "ltr";
}

export function AdminWidget(props: AdminWidgetInput) {
  const runtime = useContext(RuntimeContext), access = useContext(AccessContext), { locale } = useDeskLanguage();
  const identity = `${props.id}/${props.version ?? 1}/${props.kind}`;
  const currentIdentity = useRef(identity);
  currentIdentity.current = identity;
  const [validation, setValidation] = useState({ identity, message: "" });
  const validity = validation.identity === identity ? validation.message : "";
  const instance = useId();
  useEffect(() => setValidation((previous) => previous.identity === identity ? previous : { identity, message: "" }), [
    identity,
  ]);
  const reportValidity = useCallback((message: string) => {
    if (typeof message !== "string" || message.length > 512 || currentIdentity.current !== identity) return;
    setValidation((previous) =>
      previous.identity === identity && previous.message === message ? previous : { identity, message }
    );
  }, [identity]);
  // Hidden values and callbacks never reach trusted implementations.
  if (props.hidden || !access.read) return null;
  const id = `extension-${instance}`,
    labelledBy = id + "-label",
    describedBy = props.help || validity ? id + "-help" : undefined;
  const declaration = runtime?.manifest.extensions.flatMap((extension) => extension.widgets).find((widget) =>
    widget.id === props.id
  );
  const implementation = runtime?.options.widgets?.[props.id];
  const readOnly = !!props.readOnly || !access.write, disabled = !!props.disabled || access.busy;
  const fallback = (
    <output id={id} aria-labelledby={labelledBy} aria-describedby={describedBy} className="ps-extension-value">
      <pre>{String(props.value)}</pre>
    </output>
  );
  const common = {
    inputId: id,
    labelledBy,
    describedBy,
    required: !!props.required,
    invalid: !!props.invalid || !!validity,
    readOnly,
    disabled,
    busy: access.busy,
    deskLocale: locale,
    contentLocale: props.contentLocale,
    direction: direction(locale),
    access: { read: access.read, write: access.write },
    reportValidity,
  };
  let rendered: ReactNode = fallback;
  const compatible = props.kind === "text" ? typeof props.value === "string" : typeof props.value === "boolean";
  if (
    compatible && access.read && declaration?.version === (props.version ?? 1) && declaration.kind === props.kind &&
    implementation?.kind === props.kind
  ) {
    if (props.kind === "text" && implementation.kind === "text") {
      const Renderer = implementation.render;
      rendered = (
        <Renderer
          {...common}
          kind="text"
          value={props.value}
          onChange={(value) => {
            if (!readOnly && !disabled && typeof value === "string") props.onChange(value);
          }}
        />
      );
    }
    if (props.kind === "boolean" && implementation.kind === "boolean") {
      const Renderer = implementation.render;
      rendered = (
        <Renderer
          {...common}
          kind="boolean"
          value={props.value}
          onChange={(value) => {
            if (!readOnly && !disabled && typeof value === "boolean") props.onChange(value);
          }}
        />
      );
    }
  }
  return (
    <div className="ps-field" dir={direction(locale)}>
      <label id={labelledBy} htmlFor={id}>{props.label}</label>
      <ExtensionBoundary key={`${props.id}/${props.kind}/${props.version ?? 1}`} fallback={fallback}>
        {rendered}
      </ExtensionBoundary>
      {describedBy && <p id={describedBy} role={validity ? "alert" : undefined}>{validity || props.help}</p>}
    </div>
  );
}

function ExtensionView(
  { runtime, extension, view, state, refresh, context }: {
    runtime: Runtime;
    extension: ExtensionDefinition;
    view: ViewDefinition;
    state: UIState;
    refresh: (next: UIState) => void;
    context: DeskScreenContext;
  },
) {
  const { locale } = useDeskLanguage(),
    [, changed] = useReducer((value) => value + 1, 0),
    [problem, setProblem] = useState(""),
    [busy, setBusyState] = useState(false);
  const t = useMessages(extensionMessages);
  const lease = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const pending = useRef(new Set<AbortController>()), expired = useRef(false);
  const lifetime = useMemo(() => new AbortController(), []);
  const key = runtime.drafts.key(state, extension.owner, view.id), draft = runtime.drafts.get(key);
  const active = state.modules.some((module) => packageEqual(module.package, extension.owner));
  const release = () => {
    clearTimeout(lease.current);
    lease.current = undefined;
    setBusyState(false);
    context.setBusy(false);
  };
  const abortPending = () => {
    for (const controller of pending.current) controller.abort();
  };
  const setBusy = (value: boolean) => {
    if (value && lease.current) return;
    if (!value) abortPending();
    release();
    if (value) {
      setBusyState(true);
      context.setBusy(true);
      lease.current = setTimeout(() => {
        expired.current = true;
        abortPending();
        release();
        setProblem("timeout");
      }, 15000);
    }
  };
  useEffect(() => runtime.drafts.subscribe(changed), [runtime]);
  useEffect(() => {
    context.setDirty(draft.dirty);
  }, [draft.dirty, context.setDirty]);
  useEffect(() => () => {
    lifetime.abort();
    abortPending();
    clearTimeout(lease.current);
    context.setBusy(false);
    context.setDirty(false);
  }, []);
  const failed = (error: ExtensionProblem) => {
    abortPending();
    release();
    setProblem(expired.current && error.code === "aborted" ? "timeout" : error.code);
    if (error.code === "unauthorized" || error.code === "forbidden") context.close();
  };
  const perform = async <T,>(work: (signal: AbortSignal) => Promise<T>, requested?: AbortSignal) => {
    if (pending.current.size) throw new ExtensionProblem("busy");
    const controller = new AbortController();
    pending.current.add(controller);
    expired.current = false;
    setProblem("");
    setBusy(true);
    const signals = [lifetime.signal, controller.signal];
    if (requested) signals.push(requested);
    try {
      return await work(AbortSignal.any(signals));
    } finally {
      pending.current.delete(controller);
      release();
    }
  };
  const client = useMemo(() => {
    const base = viewClient(extension, view, state, refresh, failed);
    return {
      list: (id: string, options?: Parameters<typeof base.list>[1], requested?: AbortSignal) =>
        perform((signal) => base.list(id, options, signal), requested),
      read: (id: string, record: string, requested?: AbortSignal) =>
        perform((signal) => base.read(id, record, signal), requested),
      run: (id: string, request: Parameters<typeof base.run>[1], requested?: AbortSignal) =>
        perform((signal) => base.run(id, request, signal), requested),
    };
  }, [
    extension,
    view,
    state.siteId,
    state.actorId,
    state.modules.find((module) => packageEqual(module.package, extension.owner))?.generation,
  ]);
  const Renderer = runtime.options.views?.[view.id];
  const fallback = (
    <div>
      <p role="status">{t("This extension view is unavailable.")} {t("Your unsaved draft remains in this tab.")}</p>
      <button
        type="button"
        disabled={busy}
        onClick={() => {
          void perform((signal) => loadUIState(signal)).then(
            refresh,
            (error) => failed(error instanceof ExtensionProblem ? error : new ExtensionProblem("unavailable")),
          );
        }}
      >
        {t("Refresh extension availability")}
      </button>
    </div>
  );
  // The same page frame as core screens: padding beside the menu and the skip link's target.
  if (!active || !Renderer) return <main id="main" className="ps-main">{fallback}</main>;
  const readOnly = !!view.readOnly;
  const props: AdminViewProps = {
    owner: extension.owner,
    viewId: view.id,
    rest: context.rest,
    deskLocale: locale,
    direction: direction(locale),
    access: { read: true, write: !readOnly },
    readOnly,
    busy,
    draft: {
      ...draft,
      replace: (value, options) => runtime.drafts.set(key, value, options?.dirty ?? true),
      clear: () => runtime.drafts.clear(key),
    },
    client,
    t: (key) => labelFor(view.messages?.[key] ?? { en: key }, locale),
    navigate: (id) => context.openScreen(id),
    setBusy,
  };
  return (
    <main id="main" className="ps-main">
      <h1>{labelFor(view.title, locale)}</h1>
      {problem && (
        <p role="alert">
          {problem === "timeout"
            ? t("The operation timed out. Your draft was preserved. Try again when ready.")
            : problem === "conflict"
            ? t("This record changed. Your draft was preserved. Review it before trying again.")
            : t("The operation did not complete. Review your preserved draft before trying again.")}
        </p>
      )}
      <AccessContext.Provider value={{ read: true, write: !readOnly, busy }}>
        <ExtensionBoundary
          key={key}
          release={() => {
            abortPending();
            release();
          }}
          fallback={fallback}
        >
          <Renderer {...props} />
        </ExtensionBoundary>
      </AccessContext.Provider>
    </main>
  );
}

export function useExtensionFeatures(session: Session): DeskFeature[] {
  const runtime = useContext(RuntimeContext), { locale } = useDeskLanguage(), [state, setState] = useState<UIState>();
  const t = useMessages(extensionMessages);
  const [attempt, retry] = useReducer((count: number) => count + 1, 0);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    setFailed(false);
    setState(undefined);
    if (!runtime?.manifest.extensions.length || !can(session, "settings")) return;
    const request = new AbortController();
    loadUIState(request.signal).then((value) => {
      if (request.signal.aborted) return;
      if (value.siteId === session.site_id && value.actorId === session.user_id) setState(value);
      else setFailed(true);
    }, () => {
      if (!request.signal.aborted) setFailed(true);
    });
    return () => request.abort();
  }, [runtime, session.site_id, session.user_id, can(session, "settings"), attempt]);
  if (!runtime || !can(session, "settings")) return [];
  const current = state?.siteId === session.site_id && state?.actorId === session.user_id ? state : undefined;
  return runtime.manifest.extensions.map((extension) => {
    // Only the exact enabled package gets menu entries; a section left without entries stays out of the menu.
    const active = current?.modules.some((module) => packageEqual(module.package, extension.owner));
    const { sections, entries } = extensionMenu(extension, locale);
    return {
      key: extension.owner.ID,
      screens: extension.views.map((view) => ({
        id: view.id,
        path: viewPath(view.id),
        prefix: true,
        title: {
          catalog: { [labelFor(view.title, locale)]: labelFor(view.title, locale) },
          key: labelFor(view.title, locale),
        },
        visible: (candidate: Session) => can(candidate, "settings"),
        render: (context: DeskScreenContext) => !current ? (
          <main id="main" className="ps-main">
            {failed ? <>
              <p role="alert">{t("Could not load installed extensions.")}</p>
              <button type="button" className="rc-button" onClick={retry}>{t("Refresh extension availability")}</button>
            </> : <p role="status">{t("Loading installed extensions…")}</p>}
          </main>
        ) : (
          <ExtensionView
            key={`${current.siteId}/${current.actorId}/${extension.owner.Digest}/${view.id}`}
            runtime={runtime}
            extension={extension}
            view={view}
            state={current}
            refresh={setState}
            context={context}
          />
        ),
      })),
      menu: active ? entries : [],
      // The extension's own top-level section, built like the per-type sections.
      runtimeMenu: () => ({ sections: active ? sections : [], entries: [] }),
    };
  });
}
