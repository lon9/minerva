import { create } from "@bufbuild/protobuf";
import {
  AccessRequestSchema,
  AccessRequestStatus,
  IdentityProviderSchema,
  ProjectDeletionSummarySchema,
  ProjectDeletionTaskCountsSchema,
  ProjectState,
} from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import { countPendingAccessRequests, summarizeIdentityProviders, summarizeProjectDeletions } from "./dashboard-model";

const deletion = (state: ProjectState, failed = 0) =>
  create(ProjectDeletionSummarySchema, { state, taskCounts: create(ProjectDeletionTaskCountsSchema, { failed }) });

describe("countPendingAccessRequests", () => {
  it("counts only requests still awaiting a decision", () => {
    const requests = [
      create(AccessRequestSchema, { status: AccessRequestStatus.PENDING }),
      create(AccessRequestSchema, { status: AccessRequestStatus.APPROVED }),
      create(AccessRequestSchema, { status: AccessRequestStatus.PENDING }),
    ];

    expect(countPendingAccessRequests(requests)).toBe(2);
  });
});

describe("summarizeProjectDeletions", () => {
  it("separates the grace period, the running cascade and stuck cascades", () => {
    const summary = summarizeProjectDeletions([
      deletion(ProjectState.DELETE_REQUESTED),
      deletion(ProjectState.DELETING),
      deletion(ProjectState.DELETING, 2),
      deletion(ProjectState.DELETED),
    ]);

    expect(summary).toEqual({ graceActive: 1, cascading: 2, failed: 1 });
  });

  it("is all zero when nothing is being deleted", () => {
    expect(summarizeProjectDeletions([])).toEqual({ graceActive: 0, cascading: 0, failed: 0 });
  });
});

describe("summarizeIdentityProviders", () => {
  it("counts enabled and disabled providers", () => {
    const providers = [
      create(IdentityProviderSchema, { enabled: true }),
      create(IdentityProviderSchema, { enabled: false }),
      create(IdentityProviderSchema, { enabled: true }),
    ];

    expect(summarizeIdentityProviders(providers)).toEqual({ enabled: 2, disabled: 1 });
  });
});
