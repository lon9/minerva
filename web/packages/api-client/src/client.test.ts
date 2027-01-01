import type { DescMessage, DescMethodUnary, MessageInitShape, MessageShape } from "@bufbuild/protobuf";
import { create } from "@bufbuild/protobuf";
import type { Transport } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { createApiClients, createOperatorApiClients } from "./client.js";
import { ListOrphanedResourcesResponseSchema } from "./gen/paas/application/v1/application_platform_admin_pb.js";
import { AuditEventSchema, ListAuditEventsResponseSchema } from "./gen/paas/audit/v1/audit_pb.js";
import { ListPlatformAuditEventsResponseSchema } from "./gen/paas/audit/v1/audit_platform_pb.js";
import { DatabaseSchema, ListDatabasesResponseSchema } from "./gen/paas/database/v1/database_pb.js";
import {
  DatabaseSummarySchema,
  ListDatabasesAcrossProjectsResponseSchema,
} from "./gen/paas/database/v1/database_platform_admin_pb.js";
import { UserSchema } from "./gen/paas/iam/v1/common_pb.js";
import { ListRegisteredServicesResponseSchema } from "./gen/paas/iam/v1/iam_platform_admin_pb.js";
import {
  CollectorSourceStatusSchema,
  GetCollectorStatusResponseSchema,
} from "./gen/paas/metering/v1/metering_platform_admin_pb.js";
import { ListNotificationsResponseSchema, NotificationSchema } from "./gen/paas/notification/v1/notification_pb.js";
import { ListOrganizationsResponseSchema, OrganizationSchema } from "./gen/paas/organization/v1/organization_pb.js";
import { ListProjectsResponseSchema, ProjectSchema } from "./gen/paas/project/v1/project_pb.js";
import { ListProjectDeletionsResponseSchema } from "./gen/paas/project/v1/project_platform_pb.js";

// handleUnary receives the untyped method/input pair the real Transport
// interface would hand a protocol implementation, and returns the plain
// response message; the wrapper below packages that into a UnaryResponse.
function fakeTransport(
  handleUnary: (
    method: DescMethodUnary<DescMessage, DescMessage>,
    input: MessageInitShape<DescMessage>,
  ) => MessageShape<DescMessage>,
): Transport {
  return {
    unary: async (method, _signal, _timeoutMs, _header, input) => {
      const message = handleUnary(method, input);
      return {
        stream: false as const,
        service: method.parent,
        method,
        header: new Headers(),
        message: message as MessageShape<typeof method.output>,
        trailer: new Headers(),
      };
    },
    stream: () => {
      throw new Error("stream not supported in this fake transport");
    },
  };
}

describe("createApiClients", () => {
  it("wires GetCurrentUser through the given transport and returns a typed User", async () => {
    const transport = fakeTransport((method, input) => {
      expect(method.name).toBe("GetCurrentUser");
      expect(input).toEqual({});
      return create(UserSchema, { userId: "user-1", email: "ada@example.com" });
    });

    const clients = createApiClients(transport);
    const user = await clients.iamAdmin.getCurrentUser({});

    expect(user.userId).toBe("user-1");
    expect(user.email).toBe("ada@example.com");
  });

  it("wires ListProjects through the given transport and returns typed Projects", async () => {
    const transport = fakeTransport((method, input) => {
      expect(method.name).toBe("ListProjects");
      expect(input).toEqual({});
      return create(ListProjectsResponseSchema, {
        projects: [create(ProjectSchema, { projectId: "project-1", name: "demo" })],
      });
    });

    const clients = createApiClients(transport);
    const response = await clients.projectAdmin.listProjects({});

    expect(response.projects).toHaveLength(1);
    expect(response.projects[0].projectId).toBe("project-1");
    expect(response.projects[0].name).toBe("demo");
  });

  it("wires ListAuditEvents through the given transport and returns typed AuditEvents", async () => {
    const transport = fakeTransport((method, input) => {
      expect(method.name).toBe("ListAuditEvents");
      expect(input).toEqual({ projectId: "project-1" });
      return create(ListAuditEventsResponseSchema, {
        events: [
          create(AuditEventSchema, {
            auditEventId: "event-1",
            projectId: "project-1",
            action: "project.projects.create",
          }),
        ],
        nextPageToken: "",
      });
    });

    const clients = createApiClients(transport);
    const response = await clients.audit.listAuditEvents({ projectId: "project-1" });

    expect(response.events).toHaveLength(1);
    expect(response.events[0].auditEventId).toBe("event-1");
    expect(response.events[0].action).toBe("project.projects.create");
  });

  it("wires ListNotifications through the given transport and returns typed Notifications", async () => {
    const transport = fakeTransport((method, input) => {
      expect(method.name).toBe("ListNotifications");
      expect(input).toEqual({ unreadOnly: true });
      return create(ListNotificationsResponseSchema, {
        notifications: [create(NotificationSchema, { notificationId: "notif-1", eventType: "project.created" })],
        nextPageToken: "",
      });
    });

    const clients = createApiClients(transport);
    const response = await clients.notification.listNotifications({ unreadOnly: true });

    expect(response.notifications).toHaveLength(1);
    expect(response.notifications[0].notificationId).toBe("notif-1");
    expect(response.notifications[0].eventType).toBe("project.created");
  });

  it("wires ListOrganizations through the given transport and returns typed Organizations", async () => {
    const transport = fakeTransport((method, input) => {
      expect(method.name).toBe("ListOrganizations");
      expect(input).toEqual({});
      return create(ListOrganizationsResponseSchema, {
        organizations: [create(OrganizationSchema, { organizationId: "org-1", name: "acme" })],
      });
    });

    const clients = createApiClients(transport);
    const response = await clients.organizationAdmin.listOrganizations({});

    expect(response.organizations).toHaveLength(1);
    expect(response.organizations[0].organizationId).toBe("org-1");
    expect(response.organizations[0].name).toBe("acme");
  });
});

describe("createOperatorApiClients", () => {
  it("wires ListPlatformAuditEvents through the platform transport, not the public one", async () => {
    const platformTransport = fakeTransport((method, input) => {
      expect(method.name).toBe("ListPlatformAuditEvents");
      expect(input).toEqual({});
      return create(ListPlatformAuditEventsResponseSchema, {
        events: [create(AuditEventSchema, { auditEventId: "event-1", action: "iam.operators.grant" })],
        nextPageToken: "",
      });
    });
    const publicTransport = fakeTransport(() => {
      throw new Error("should not be called on the public transport");
    });

    const clients = createOperatorApiClients(publicTransport, platformTransport);
    const response = await clients.auditPlatform.listPlatformAuditEvents({});

    expect(response.events).toHaveLength(1);
    expect(response.events[0].action).toBe("iam.operators.grant");
  });

  it("wires GetCurrentUser and ListProjects through the public transport, not the platform one", async () => {
    const publicTransport = fakeTransport((method, input) => {
      if (method.name === "GetCurrentUser") {
        expect(input).toEqual({});
        return create(UserSchema, { userId: "user-1", email: "ada@example.com" });
      }
      expect(method.name).toBe("ListProjects");
      return create(ListProjectsResponseSchema, { projects: [] });
    });
    const platformTransport = fakeTransport(() => {
      throw new Error("should not be called on the platform transport");
    });

    const clients = createOperatorApiClients(publicTransport, platformTransport);
    const user = await clients.iamAdmin.getCurrentUser({});
    const projects = await clients.projectAdmin.listProjects({});

    expect(user.userId).toBe("user-1");
    expect(projects.projects).toHaveLength(0);
  });

  it("wires NotificationPlatformAdminService.ListNotifications through the platform transport, not the public one", async () => {
    const platformTransport = fakeTransport((method, input) => {
      expect(method.name).toBe("ListNotifications");
      expect(input).toEqual({});
      return create(ListNotificationsResponseSchema, {
        notifications: [create(NotificationSchema, { notificationId: "notif-1", eventType: "iam.operators.grant" })],
        nextPageToken: "",
      });
    });
    const publicTransport = fakeTransport(() => {
      throw new Error("should not be called on the public transport");
    });

    const clients = createOperatorApiClients(publicTransport, platformTransport);
    const response = await clients.notificationPlatform.listNotifications({});

    expect(response.notifications).toHaveLength(1);
    expect(response.notifications[0].notificationId).toBe("notif-1");
  });

  it("wires ProjectPlatformAdminService.ListProjectDeletions through the platform transport, not the public one", async () => {
    const platformTransport = fakeTransport((method, input) => {
      expect(method.name).toBe("ListProjectDeletions");
      expect(input).toEqual({});
      return create(ListProjectDeletionsResponseSchema, { deletions: [], nextPageToken: "" });
    });
    const publicTransport = fakeTransport(() => {
      throw new Error("should not be called on the public transport");
    });

    const clients = createOperatorApiClients(publicTransport, platformTransport);
    const response = await clients.projectPlatformAdmin.listProjectDeletions({});

    expect(response.deletions).toHaveLength(0);
  });

  it("wires ApplicationPlatformAdminService.ListOrphanedResources through the platform transport, not the public one", async () => {
    const platformTransport = fakeTransport((method, input) => {
      expect(method.name).toBe("ListOrphanedResources");
      expect(input).toEqual({});
      return create(ListOrphanedResourcesResponseSchema, { resources: [], counts: [], truncated: false });
    });
    const publicTransport = fakeTransport(() => {
      throw new Error("should not be called on the public transport");
    });

    const clients = createOperatorApiClients(publicTransport, platformTransport);
    const response = await clients.applicationPlatformAdmin.listOrphanedResources({});

    expect(response.resources).toHaveLength(0);
  });

  it("wires IamPlatformAdminService.ListRegisteredServices through the platform transport", async () => {
    const platformTransport = fakeTransport((method) => {
      expect(method.name).toBe("ListRegisteredServices");
      return create(ListRegisteredServicesResponseSchema, { services: [] });
    });
    const publicTransport = fakeTransport(() => {
      throw new Error("should not be called on the public transport");
    });

    const clients = createOperatorApiClients(publicTransport, platformTransport);
    const response = await clients.iamPlatformAdmin.listRegisteredServices({});

    expect(response.services).toHaveLength(0);
  });
});

describe("Database clients", () => {
  it("wires ListDatabases on the tenant client set", async () => {
    const transport = fakeTransport((method, input) => {
      expect(method.name).toBe("ListDatabases");
      expect(input).toMatchObject({ projectId: "p1", environmentId: "e1" });
      return create(ListDatabasesResponseSchema, { databases: [create(DatabaseSchema, { databaseId: "db-1" })] });
    });

    const clients = createApiClients(transport);
    const response = await clients.databaseAdmin.listDatabases({ projectId: "p1", environmentId: "e1" });

    expect(response.databases[0].databaseId).toBe("db-1");
  });

  it("wires ListDatabasesAcrossProjects on the operator client set's platform transport only", async () => {
    const publicTransport = fakeTransport(() => {
      throw new Error("the public transport must not carry DatabasePlatformAdminService");
    });
    const platformTransport = fakeTransport((method) => {
      expect(method.name).toBe("ListDatabasesAcrossProjects");
      return create(ListDatabasesAcrossProjectsResponseSchema, {
        databases: [create(DatabaseSummarySchema, { databaseId: "db-1", clusterId: "west" })],
      });
    });

    const clients = createOperatorApiClients(publicTransport, platformTransport);
    const response = await clients.databasePlatform.listDatabasesAcrossProjects({});

    expect(response.databases[0].clusterId).toBe("west");
  });

  it("wires GetCollectorStatus on the operator client set's platform transport only", async () => {
    const publicTransport = fakeTransport(() => {
      throw new Error("the public transport must not carry MeteringPlatformAdminService");
    });
    const platformTransport = fakeTransport((method) => {
      expect(method.name).toBe("GetCollectorStatus");
      return create(GetCollectorStatusResponseSchema, {
        sources: [create(CollectorSourceStatusSchema, { source: "compute" })],
      });
    });

    const clients = createOperatorApiClients(publicTransport, platformTransport);
    const response = await clients.meteringPlatform.getCollectorStatus({});

    expect(response.sources[0].source).toBe("compute");
  });
});
