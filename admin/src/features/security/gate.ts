import {useState} from "react";
import {applyGatePolicy, gateState, GateError} from "./security-api";
import type {GatePolicy, GateSite} from "./security-api";
import {useResource} from "./ui/parts";
import type {Resource} from "./ui/parts";

export interface GateOutcome {saved: boolean; message?: string; stale?: boolean;}

export interface Gate extends Resource<GateSite> {
  enabled: boolean;
  pending: boolean;
  outcome?: GateOutcome;
  clearOutcome: () => void;
  /** Applies a complete policy on top of the active revision this screen read. */
  apply: (policy: GatePolicy | undefined) => Promise<boolean>;
}

/**
 * The Aegrail Gate state for a screen, when the server runs Gate for this site. Changes go
 * through Gate's own versioned JSON apply: a stale revision is refused and nothing merges.
 */
export function useGate(enabled: boolean, siteID: string | undefined): Gate {
  const resource = useResource(enabled ? gateState : undefined);
  const [pending, setPending] = useState(false);
  const [outcome, setOutcome] = useState<GateOutcome>();
  const apply = async (policy: GatePolicy | undefined) => {
    const active = resource.data?.active;
    if (!policy || !active || !siteID) return false;
    setPending(true);
    setOutcome(undefined);
    try {
      resource.replace(await applyGatePolicy(siteID, active.version, policy));
      setOutcome({saved: true});
      return true;
    } catch (error) {
      const stale = error instanceof GateError && error.status === 409;
      setOutcome({saved: false, stale, message: error instanceof Error ? error.message : undefined});
      if (stale) resource.reload();
      return false;
    } finally {
      setPending(false);
    }
  };
  return {...resource, enabled, pending, outcome, clearOutcome: () => setOutcome(undefined), apply};
}
