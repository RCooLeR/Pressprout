import {useState} from "react";
import {applyGatePolicy, gateState, GateError, releaseGateBlock} from "./security-api";
import type {GatePolicy, GateSite} from "./security-api";
import {useResource} from "./ui/parts";
import type {Resource} from "./ui/parts";

export interface GateOutcome {saved: boolean; message?: string; stale?: boolean; released?: string;}

export interface Gate extends Resource<GateSite> {
  enabled: boolean;
  pending: boolean;
  outcome?: GateOutcome;
  clearOutcome: () => void;
  /** Applies a complete policy on top of the active revision this screen read. */
  apply: (policy: GatePolicy | undefined) => Promise<boolean>;
  /** Releases one temporary block of an address. */
  release: (ip: string) => Promise<boolean>;
}

/**
 * The Aegrail Gate state for a screen, when the server runs Gate for this site. Changes go
 * through Gate's own versioned JSON apply: a stale revision is refused and nothing merges.
 */
export function useGate(enabled: boolean, siteID: string | undefined): Gate {
  const resource = useResource(enabled ? gateState : undefined);
  const [pending, setPending] = useState(false);
  const [outcome, setOutcome] = useState<GateOutcome>();
  const run = async (change: (site: string, version: number) => Promise<GateSite>, success: GateOutcome) => {
    const active = resource.data?.active;
    if (!active || !siteID) return false;
    setPending(true);
    setOutcome(undefined);
    try {
      resource.replace(await change(siteID, active.version));
      setOutcome(success);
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
  const apply = async (policy: GatePolicy | undefined) =>
    policy ? run((site, version) => applyGatePolicy(site, version, policy), {saved: true}) : false;
  const release = (ip: string) => run((site, version) => releaseGateBlock(site, version, ip), {saved: true, released: ip});
  return {...resource, enabled, pending, outcome, clearOutcome: () => setOutcome(undefined), apply, release};
}
