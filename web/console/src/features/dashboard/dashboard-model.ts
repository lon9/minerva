import {
  type Application,
  type Build,
  type Database,
  type Function as FunctionResource,
  ResourcePhase,
} from "@minerva/api-client";
import { isFailed } from "../../lib/resource-status";
import { applicationFailure, applicationState } from "../applications/application-status";
import { statusProblem } from "../databases/database-status";
import { displayNameOf } from "../functions/function-model";
import { functionState } from "../functions/function-status";

/** How many resources of one kind are in each state; the states add up to `total`. */
export interface HealthTally {
  total: number;
  ready: number;
  inProgress: number;
  problem: number;
  /** Stopped by the user: a suspended Application, a stopped Database. */
  suspended: number;
  /** Nothing to serve yet: an Application never deployed, a Function without an active version. */
  notDeployed: number;
}

export const EMPTY_TALLY: HealthTally = {
  total: 0,
  ready: 0,
  inProgress: 0,
  problem: 0,
  suspended: 0,
  notDeployed: 0,
};

type Bucket = Exclude<keyof HealthTally, "total">;

function tally<T>(items: readonly T[], classify: (item: T) => Bucket): HealthTally {
  const result: HealthTally = { ...EMPTY_TALLY };
  for (const item of items) {
    result.total += 1;
    result[classify(item)] += 1;
  }
  return result;
}

export function addTallies(a: HealthTally, b: HealthTally): HealthTally {
  return {
    total: a.total + b.total,
    ready: a.ready + b.ready,
    inProgress: a.inProgress + b.inProgress,
    problem: a.problem + b.problem,
    suspended: a.suspended + b.suspended,
    notDeployed: a.notDeployed + b.notDeployed,
  };
}

export function tallyApplications(apps: readonly Application[]): HealthTally {
  return tally(apps, (app) => {
    const state = applicationState(app);
    if (state === "running") return "ready";
    if (state === "failed") return "problem";
    return state === "provisioning" ? "inProgress" : state;
  });
}

export function tallyFunctions(fns: readonly FunctionResource[]): HealthTally {
  return tally(fns, (fn) => {
    const state = functionState(fn);
    if (state === "ready") return "ready";
    if (state === "pending") return "inProgress";
    return state === "notReady" ? "problem" : "notDeployed";
  });
}

export function tallyDatabases(dbs: readonly Database[]): HealthTally {
  return tally(dbs, (db) => {
    switch (db.status?.phase) {
      case ResourcePhase.AVAILABLE:
        return "ready";
      case ResourcePhase.IN_PROGRESS:
        return "inProgress";
      case ResourcePhase.FAILED:
        return "problem";
      case ResourcePhase.STOPPED:
        return "suspended";
      default:
        // Being created, deleted or not yet reported.
        return "inProgress";
    }
  });
}

function createSeconds(build: Build): bigint {
  return build.createTime?.seconds ?? 0n;
}

/** Failed Builds, newest first. */
export function recentFailedBuilds(builds: readonly Build[], limit: number): Build[] {
  return builds
    .filter((build) => isFailed(build.status))
    .sort((a, b) => (createSeconds(b) > createSeconds(a) ? 1 : createSeconds(b) < createSeconds(a) ? -1 : 0))
    .slice(0, limit);
}

export type OnboardingStepId = "environment" | "application" | "build" | "release";

export interface OnboardingStep {
  id: OnboardingStepId;
  done: boolean;
}

export interface OnboardingInput {
  environments: number;
  applications: readonly Application[];
  builds: number;
}

/** The first-deploy path in order; a step counts as done from what exists, not from clicks. */
export function onboardingSteps({ environments, applications, builds }: OnboardingInput): OnboardingStep[] {
  return [
    { id: "environment", done: environments > 0 },
    { id: "application", done: applications.length > 0 },
    { id: "build", done: builds > 0 },
    { id: "release", done: applications.some((app) => app.activeReleaseRef !== "") },
  ];
}

export interface AttentionItem {
  kind: "application" | "function" | "database";
  id: string;
  name: string;
  environmentId: string;
  /** Why it needs attention; empty when the resource reports nothing. */
  reason: string;
}

function joinReason(reason: string, message: string): string {
  if (reason === "") return message;
  return message === "" ? reason : `${reason}: ${message}`;
}

/** Failed or not-ready resources, in the order Applications, Functions, Databases. */
export function attentionItems(input: {
  applications: readonly Application[];
  functions: readonly FunctionResource[];
  databases: readonly Database[];
}): AttentionItem[] {
  const apps = input.applications.flatMap((app): AttentionItem[] => {
    const failure = applicationFailure(app);
    if (failure === undefined) return [];
    return [
      {
        kind: "application",
        id: app.applicationId,
        name: app.displayName || app.applicationId,
        environmentId: app.environmentId,
        reason: joinReason(failure.reason, failure.message),
      },
    ];
  });
  const fns = input.functions.flatMap((fn): AttentionItem[] => {
    if (!isFailed(fn.status)) return [];
    return [
      {
        kind: "function",
        id: fn.functionId,
        name: displayNameOf(fn),
        environmentId: fn.environmentId,
        reason: joinReason(fn.status?.reason ?? "", fn.status?.message ?? ""),
      },
    ];
  });
  const dbs = input.databases.flatMap((db): AttentionItem[] =>
    isFailed(db.status)
      ? [
          {
            kind: "database",
            id: db.databaseId,
            name: db.displayName || db.databaseId,
            environmentId: db.environmentId,
            reason: statusProblem(db),
          },
        ]
      : [],
  );
  return [...apps, ...fns, ...dbs];
}

export interface EnvironmentProblemCount {
  environmentId: string;
  count: number;
}

/** How many problem resources of one kind each Environment holds, the worst first. */
export function problemBreakdown(
  items: readonly AttentionItem[],
  kind: AttentionItem["kind"],
): EnvironmentProblemCount[] {
  const counts = new Map<string, number>();
  for (const item of items) {
    if (item.kind === kind) counts.set(item.environmentId, (counts.get(item.environmentId) ?? 0) + 1);
  }
  return [...counts].map(([environmentId, count]) => ({ environmentId, count })).sort((a, b) => b.count - a.count);
}
