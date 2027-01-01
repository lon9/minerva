import { ActorType, Outcome } from "@minerva/api-client";

/** Filter fields kept in the URL query so a copied link reproduces the view. */
export interface AuditFilters {
  actorId: string;
  actorType: ActorType;
  action: string;
  resourceType: string;
  resourceId: string;
  outcome: Outcome;
  from: string;
  to: string;
  operatorOnly: boolean;
}

// URL values are readable names, not proto numbers, so links survive enum renumbering.
const ACTOR_TYPE_BY_PARAM: Record<string, ActorType> = {
  user: ActorType.USER,
  serviceAccount: ActorType.SERVICE_ACCOUNT,
  operator: ActorType.OPERATOR,
};

const OUTCOME_BY_PARAM: Record<string, Outcome> = {
  success: Outcome.SUCCESS,
  denied: Outcome.DENIED,
  error: Outcome.ERROR,
};

function paramFor<V>(table: Record<string, V>, value: V): string {
  return Object.entries(table).find(([, v]) => v === value)?.[0] ?? "";
}

export const actorTypeFromParam = (param: string): ActorType => ACTOR_TYPE_BY_PARAM[param] ?? ActorType.UNSPECIFIED;
export const actorTypeToParam = (type: ActorType): string => paramFor(ACTOR_TYPE_BY_PARAM, type);
export const outcomeFromParam = (param: string): Outcome => OUTCOME_BY_PARAM[param] ?? Outcome.UNSPECIFIED;
export const outcomeToParam = (outcome: Outcome): string => paramFor(OUTCOME_BY_PARAM, outcome);

export const ACTOR_TYPE_LABEL_KEYS: Record<number, string> = {
  [ActorType.USER]: "audit.actorUser",
  [ActorType.SERVICE_ACCOUNT]: "audit.actorServiceAccount",
  [ActorType.OPERATOR]: "audit.actorOperator",
};

export const OUTCOME_LABEL_KEYS: Record<number, string> = {
  [Outcome.SUCCESS]: "audit.outcomeSuccess",
  [Outcome.DENIED]: "audit.outcomeDenied",
  [Outcome.ERROR]: "audit.outcomeError",
};

export const OUTCOME_TONES: Record<number, "success" | "warning" | "destructive"> = {
  [Outcome.SUCCESS]: "success",
  [Outcome.DENIED]: "warning",
  [Outcome.ERROR]: "destructive",
};

/** Start of the given local day, as the proto timestamp the API expects. */
export function timestampFromDateInput(value: string): { seconds: bigint } | undefined {
  if (!value) return undefined;
  const millis = new Date(value).getTime();
  if (Number.isNaN(millis)) return undefined;
  return { seconds: BigInt(Math.floor(millis / 1000)) };
}
