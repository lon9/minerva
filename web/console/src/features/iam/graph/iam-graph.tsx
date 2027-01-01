import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Background,
  type Connection,
  Controls,
  type Edge,
  type EdgeChangeset,
  type Node,
  type NodeChangeset,
  ReactFlow,
  type ReactFlowInstance,
} from "@xyflow/react";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import "@xyflow/react/dist/style.css";
import "./iam-graph.css";
import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { type OneTimeSecret, OneTimeSecretDialog } from "@minerva/shell";
import {
  Button,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
  FormField,
  Input,
  PageHeader,
  useToast,
} from "@minerva/ui";
import { useCurrentProject } from "../../../lib/current-project-context";
import { useStableByKey } from "../../../lib/use-stable-by-key";
import { RoleManagerPanel } from "../role-manager-panel";
import { useOrganizationUsers } from "../use-organization-users";
import { EdgeLabelLayoutProvider } from "./edge-label-layout";
import { performConnect, performEdgeDelete, performNodeDelete } from "./graph-actions";
import { computeAutoArrangePositions, computeLayeredPositions } from "./graph-layout";
import {
  annotateNodesWithInheritedRoles,
  annotateNodesWithRoles,
  buildEffectiveRolesByNodeId,
  buildEntityNodes,
  buildGraphUsers,
  buildMembershipEdges,
  buildRoleBindingsByNodeId,
  buildRoleNamesByNodeId,
  type DeletableEntityKind,
  type GraphEdge,
  type GraphEdgeData,
  type GraphNode,
  parseNodeId,
} from "./graph-model";
import { IamEntityNode } from "./iam-entity-node";
import { IamNodeInspector } from "./iam-node-inspector";
import { IamRelationEdge } from "./iam-relation-edge";

const nodeTypes = { iamEntity: IamEntityNode };
const edgeTypes = { iamRelation: IamRelationEdge };

interface IamGraphProps {
  apiClients: ApiClients;
}

export function IamGraph({ apiClients }: IamGraphProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const { projectId } = useCurrentProject();
  const queryClient = useQueryClient();
  const [newGroupName, setNewGroupName] = useState("");
  const [newServiceAccountName, setNewServiceAccountName] = useState("");
  const [oneTimeSecret, setOneTimeSecret] = useState<OneTimeSecret | null>(null);
  const [nodes, setNodes] = useState<GraphNode[]>([]);
  const [edges, setEdges] = useState<GraphEdge[]>([]);
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
  const [roleManagerOpen, setRoleManagerOpen] = useState(false);
  const [rfInstance, setRfInstance] = useState<ReactFlowInstance | null>(null);
  // Guards the auto-arrange-on-load effect below so it fires once per
  // project selection (including a fresh page reload) rather than on every
  // background refetch triggered by invalidateEntities/invalidateRelationships.
  const hasAutoArrangedRef = useRef(false);
  const lastProjectRef = useRef(projectId);

  // The selected organization's members: the users a role can be granted to
  // from this graph. Users outside it that this project already refers to are
  // added when the nodes are built below.
  const { users: organizationUsers, isPending: organizationUsersPending } = useOrganizationUsers(apiClients);
  const serviceAccountsQuery = useQuery({
    queryKey: ["graph-service-accounts", projectId],
    queryFn: async () => apiClients.iamAdmin.listServiceAccounts({ projectId }),
    enabled: !!projectId,
  });
  const groupsQuery = useQuery({
    queryKey: ["graph-groups", projectId],
    queryFn: async () => apiClients.iamAdmin.listGroups({ projectId }),
    enabled: !!projectId,
  });
  const rolesQuery = useQuery({
    queryKey: ["graph-roles", projectId],
    queryFn: async () => apiClients.iamAdmin.listRoles({ projectId }),
    enabled: !!projectId,
  });
  const roleBindingsQuery = useQuery({
    queryKey: ["graph-role-bindings", projectId],
    queryFn: async () => apiClients.iamAdmin.listRoleBindings({ projectId }),
    enabled: !!projectId,
  });

  const groupIds = (groupsQuery.data?.groups ?? []).map((group: any) => group.groupId as string);
  const groupMembersQueries = useQueries({
    queries: groupIds.map((groupId: string) => ({
      queryKey: ["graph-group-members", groupId],
      queryFn: async () => apiClients.iamAdmin.listGroupMembers({ groupId }),
      enabled: !!projectId,
    })),
  });
  // useQueries returns a new array identity every render even when the
  // underlying data hasn't changed, so it can't be used directly as an effect
  // dependency below without triggering an infinite render loop. This
  // fingerprint is a stable primitive that only changes once a fetch settles.
  const groupMembersFingerprint = groupMembersQueries.map((q) => q.dataUpdatedAt).join(",");
  // Re-keyed by the ids / the fingerprint so the effect below can depend on the values it reads.
  const stableGroupIds = useStableByKey(groupIds, groupIds.join(","));
  const groupMembers = useStableByKey(
    groupMembersQueries.map((query) => query.data?.members ?? []),
    `${groupIds.join(",")}|${groupMembersFingerprint}`,
  );

  const reportFailure = useCallback(
    (message: string): void => toast({ title: message, variant: "destructive" }),
    [toast],
  );

  const invalidateRelationships = useCallback((): void => {
    queryClient.invalidateQueries({ queryKey: ["graph-group-members"] });
  }, [queryClient]);

  const invalidateEntities = useCallback((): void => {
    queryClient.invalidateQueries({ queryKey: ["graph-groups", projectId] });
    queryClient.invalidateQueries({ queryKey: ["graph-service-accounts", projectId] });
  }, [queryClient, projectId]);

  const invalidateRoleBindings = useCallback((): void => {
    queryClient.invalidateQueries({ queryKey: ["graph-role-bindings", projectId] });
  }, [queryClient, projectId]);

  const roleNameById = useMemo(
    () => new Map((rolesQuery.data?.roles ?? []).map((role: any) => [role.roleId as string, role.name as string])),
    [rolesQuery.data],
  );
  const roleBindingsByNodeId = useMemo(
    () => buildRoleBindingsByNodeId(roleBindingsQuery.data?.roleBindings ?? [], roleNameById),
    [roleBindingsQuery.data, roleNameById],
  );

  // Nodes and edges are computed together (rather than in separate effects)
  // because laying nodes out left-to-right, parent-to-child requires knowing
  // the membership edges up front.
  // Reset the auto-arrange-on-load guard whenever the selected project
  // changes, so switching projects (not just a full page reload) also gets
  // one fresh auto-arrange once that project's data has loaded.
  useEffect(() => {
    if (lastProjectRef.current !== projectId) {
      lastProjectRef.current = projectId;
      hasAutoArrangedRef.current = false;
    }
    if (!projectId) {
      setNodes([]);
      setEdges([]);
      return;
    }

    const roleNamesByNodeId = buildRoleNamesByNodeId(roleBindingsQuery.data?.roleBindings ?? [], roleNameById);
    const membershipSources = stableGroupIds.map((groupId: string, index: number) => ({
      groupId,
      members: groupMembers[index] ?? [],
    }));
    const referencedPrincipals = [
      ...(roleBindingsQuery.data?.roleBindings ?? []).flatMap((binding: any) =>
        binding.principal ? [binding.principal] : [],
      ),
      ...membershipSources.flatMap((source: any) => source.members),
    ];
    const freshNodes = annotateNodesWithRoles(
      buildEntityNodes({
        users: buildGraphUsers(organizationUsers, referencedPrincipals),
        serviceAccounts: (serviceAccountsQuery.data?.serviceAccounts ?? []).map(({ serviceAccountId, name }) => ({
          id: serviceAccountId,
          name,
        })),
        groups: (groupsQuery.data?.groups ?? []).map(({ groupId, name }) => ({ id: groupId, name })),
      }),
      roleNamesByNodeId,
    );
    const freshEdges = buildMembershipEdges(membershipSources);

    // Captured now rather than read inside the updater below: `setNodes`
    // takes a functional updater, and React does not necessarily invoke it
    // synchronously at this call site — it can run during reconciliation,
    // which happens after every effect in this same commit has already
    // fired. The "flip" effect further down mutates this same ref
    // synchronously and immediately once loading completes, so reading the
    // ref *inside* the updater risked seeing it already flipped to `true`
    // by that later effect, even though this effect run is the one with
    // the just-completed, edge-complete data that should still take the
    // full-arrange branch. Snapshotting it here ties the branch to this
    // effect's own state as of when it actually ran.
    const isStillLoadingForTheFirstTime = !hasAutoArrangedRef.current;

    setNodes((current) => {
      // Until this project's data has finished its first load, every pass
      // through this effect (one per query settling) lays the
      // currently-known nodes out with the same grid-packing algorithm as
      // the manual "Auto Arrange" button, recomputed from scratch each
      // time. That means the very first paint a user sees — including on a
      // fresh page reload — is already the packed layout, rather than
      // committing a plain row-by-row placement first and then jumping to
      // the packed one a moment later once loading finishes. There is
      // nothing to preserve yet at this stage (the user hasn't had a
      // chance to drag anything before the graph has even finished
      // loading), so a full recompute here is free.
      if (isStillLoadingForTheFirstTime) {
        const positions = computeAutoArrangePositions(freshNodes, freshEdges);
        return freshNodes.map((node) => ({ ...node, position: positions.get(node.id) ?? node.position }));
      }

      // Once the graph has loaded once, later passes (new entity created,
      // role binding changed, etc.) only need to seat newly-discovered
      // nodes onto a free row, using the existing positions map as a
      // baseline — this is what leaves a user's manual drag untouched
      // rather than re-packing the whole canvas out from under them.
      const positionById = new Map(current.map((node) => [node.id, node.position]));
      const layeredPositions = computeLayeredPositions(freshNodes, freshEdges, positionById);
      return freshNodes.map((node) => ({
        ...node,
        position: layeredPositions.get(node.id) ?? node.position,
      }));
    });
    setEdges(freshEdges);
  }, [
    projectId,
    organizationUsers,
    serviceAccountsQuery.data,
    groupsQuery.data,
    roleBindingsQuery.data,
    roleNameById,
    stableGroupIds,
    groupMembers,
  ]);

  useEffect(() => {
    if (selectedNodeId && !nodes.some((node) => node.id === selectedNodeId)) {
      setSelectedNodeId(null);
    }
  }, [nodes, selectedNodeId]);

  // A group's roles apply to everything it (transitively) contains, so a
  // member's effective roles include its own bindings plus every ancestor
  // group's roles. Derived from `nodes`/`edges` state rather than recomputed
  // in the fetch effect above, since it only depends on their final shape.
  const effectiveRolesByNodeId = useMemo(() => {
    const labelByNodeId = new Map(nodes.map((node) => [node.id, node.data.label]));
    const ownRoleNamesByNodeId = new Map(nodes.map((node) => [node.id, node.data.roleNames]));
    return buildEffectiveRolesByNodeId(
      nodes.map((node) => node.id),
      edges,
      ownRoleNamesByNodeId,
      labelByNodeId,
    );
  }, [nodes, edges]);

  const canvasNodes = useMemo(
    () => annotateNodesWithInheritedRoles(nodes, effectiveRolesByNodeId),
    [nodes, effectiveRolesByNodeId],
  );

  // `fitView` on <ReactFlow> only fits at mount, but the graph's nodes load
  // asynchronously after the entity/membership queries resolve, so the
  // canvas must be re-fit once real nodes actually arrive (including on a
  // fresh page reload) rather than only once at the initial empty render.
  useEffect(() => {
    if (rfInstance && nodes.length > 0) {
      rfInstance.fitView({ padding: 0.2 });
    }
  }, [rfInstance, nodes.length]);

  // Once every query behind the graph — including the per-group membership
  // queries, which only exist once groupsQuery itself has resolved — has
  // finished its *initial* fetch, the node-building effect above has
  // already committed the final grid-packed auto-arrange layout (see the
  // `!hasAutoArrangedRef.current` branch there). This effect just flips the
  // guard so later updates (new entity created, role binding changed, etc.)
  // switch to preserving the user's drag instead of re-packing the canvas,
  // and does one final fit-to-view now that the graph has reached its full
  // size.
  //
  // `isPending` (true from a query's creation until it has data or an
  // error, full stop) rather than `isLoading` (`isPending && isFetching`)
  // is what's checked here: the per-group membership queries are created
  // dynamically from `groupIds`, which only becomes non-empty the instant
  // groupsQuery itself resolves. On that exact render a brand-new
  // membership query can report `isLoading: false` for one tick — its
  // `fetchStatus` is still `"idle"` because the actual fetch hasn't
  // dispatched yet — even though it has no data. That made this flip early,
  // before the membership (and its "has member" edge) was known, so the
  // graph's real final auto-arrange ran edge-blind and the edge landed only
  // once the membership query resolved — on the "preserve existing
  // positions" branch below (hasAutoArrangedRef.current already true by
  // then), which never repositions an already-placed node.
  const allInitialDataLoaded =
    !organizationUsersPending &&
    !serviceAccountsQuery.isPending &&
    !groupsQuery.isPending &&
    !rolesQuery.isPending &&
    !roleBindingsQuery.isPending &&
    groupMembersQueries.every((query) => !query.isPending);

  useEffect(() => {
    if (hasAutoArrangedRef.current || !allInitialDataLoaded || nodes.length === 0) return;

    hasAutoArrangedRef.current = true;
    requestAnimationFrame(() => rfInstance?.fitView({ padding: 0.2 }));
  }, [allInitialDataLoaded, nodes.length, rfInstance]);

  const onNodesChange = useCallback((changes: NodeChangeset) => {
    setNodes((current) => changes.applyTo(current) as GraphNode[]);
  }, []);

  // On-demand full relayout: unlike the load effect above (which only seats
  // newly-discovered nodes, preserving any position the user dragged),
  // pressing this recomputes every node's position from scratch so the
  // whole canvas is regrouped and spread out. Deferred to an explicit action
  // rather than running automatically so dragged positions aren't silently
  // reset on every data refetch.
  const handleAutoArrange = useCallback(() => {
    setNodes((current) => {
      const positions = computeAutoArrangePositions(current, edges);
      return current.map((node) => ({ ...node, position: positions.get(node.id) ?? node.position }));
    });
    requestAnimationFrame(() => rfInstance?.fitView({ padding: 0.2 }));
  }, [edges, rfInstance]);

  const onEdgesChange = useCallback((changes: EdgeChangeset) => {
    setEdges((current) => changes.applyTo(current) as GraphEdge[]);
  }, []);

  const onConnect = useCallback(
    (connection: Connection) => {
      if (!projectId) return;
      performConnect(apiClients, connection, t).then((result) => {
        if (!result.ok) reportFailure(result.error ?? t("graph.connectionFailed"));
        invalidateRelationships();
      });
    },
    [apiClients, projectId, invalidateRelationships, reportFailure, t],
  );

  const onNodesDelete = useCallback(
    (deleted: Node[]) => {
      deleted.forEach((node) => {
        const parsed = parseNodeId(node.id);
        if (!parsed || parsed.kind === "user") return;

        performNodeDelete(apiClients, parsed.kind as DeletableEntityKind, parsed.entityId, t).then((result) => {
          if (!result.ok) reportFailure(result.error ?? t("graph.nodeDeleteFailed"));
          invalidateEntities();
        });
      });
    },
    [apiClients, invalidateEntities, reportFailure, t],
  );

  const onEdgesDelete = useCallback(
    (deleted: Edge[]) => {
      deleted.forEach((edge) => {
        const data = edge.data as GraphEdgeData | undefined;
        if (!data) return;

        performEdgeDelete(apiClients, data, t).then((result) => {
          if (!result.ok) reportFailure(result.error ?? t("graph.edgeDeleteFailed"));
          invalidateRelationships();
        });
      });
    },
    [apiClients, invalidateRelationships, reportFailure, t],
  );

  const onNodeClick = useCallback((_event: React.MouseEvent, node: Node) => {
    setSelectedNodeId(node.id);
  }, []);

  const onPaneClick = useCallback(() => {
    setSelectedNodeId(null);
  }, []);

  const createGroupMutation = useMutation({
    mutationFn: async () => {
      return apiClients.iamAdmin.createGroup({ projectId, name: newGroupName.trim() });
    },
    onSuccess: () => {
      setNewGroupName("");
      invalidateEntities();
    },
    onError: (error) => reportFailure(getErrorMessage(error, t("graph.createGroupFailed"))),
  });

  const createServiceAccountMutation = useMutation({
    mutationFn: async () => {
      return apiClients.iamAdmin.createServiceAccount({ projectId, name: newServiceAccountName.trim() });
    },
    onSuccess: (response: any) => {
      setOneTimeSecret({ clientId: response.clientId, clientSecret: response.clientSecret });
      setNewServiceAccountName("");
      invalidateEntities();
    },
    onError: (error) => reportFailure(getErrorMessage(error, t("graph.createServiceAccountFailed"))),
  });

  const handleCreateGroup = (e: React.FormEvent): void => {
    e.preventDefault();
    createGroupMutation.mutate();
  };

  const handleCreateServiceAccount = (e: React.FormEvent): void => {
    e.preventDefault();
    createServiceAccountMutation.mutate();
  };

  const selectedNode = nodes.find((node) => node.id === selectedNodeId) ?? null;

  return (
    <div className="flex h-full flex-col p-4">
      <PageHeader title={t("graph.title")} description={t("graph.description")} />

      <OneTimeSecretDialog secret={oneTimeSecret} onClose={() => setOneTimeSecret(null)} />

      <div className="mb-2 flex flex-wrap items-end gap-4">
        <form onSubmit={handleCreateGroup} className="flex items-end gap-2">
          <FormField label={t("graph.groupName")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                value={newGroupName}
                onChange={(e) => setNewGroupName(e.target.value)}
                placeholder={t("graph.groupNamePlaceholder")}
                autoComplete="off"
              />
            )}
          </FormField>
          <Button type="submit" disabled={newGroupName.trim() === "" || createGroupMutation.isPending}>
            {t("graph.addGroup")}
          </Button>
        </form>

        <form onSubmit={handleCreateServiceAccount} className="flex items-end gap-2">
          <FormField label={t("graph.serviceAccountName")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                value={newServiceAccountName}
                onChange={(e) => setNewServiceAccountName(e.target.value)}
                placeholder={t("graph.serviceAccountNamePlaceholder")}
                autoComplete="off"
              />
            )}
          </FormField>
          <Button
            type="submit"
            disabled={newServiceAccountName.trim() === "" || createServiceAccountMutation.isPending}
          >
            {t("graph.addServiceAccount")}
          </Button>
        </form>

        <Dialog open={roleManagerOpen} onOpenChange={setRoleManagerOpen}>
          <DialogTrigger asChild>
            <Button variant="outline">{t("graph.manageRoles")}</Button>
          </DialogTrigger>
          <DialogContent className="max-h-[85vh] max-w-3xl overflow-y-auto" aria-describedby={undefined}>
            <DialogHeader>
              <DialogTitle>{t("graph.manageRoles")}</DialogTitle>
            </DialogHeader>
            <RoleManagerPanel apiClients={apiClients} />
          </DialogContent>
        </Dialog>

        <Button variant="outline" onClick={handleAutoArrange} disabled={nodes.length === 0}>
          {t("graph.autoArrange")}
        </Button>
      </div>

      <div className="relative flex-1 min-h-[480px] border border-input rounded iam-graph-canvas">
        <EdgeLabelLayoutProvider>
          <ReactFlow
            nodes={canvasNodes}
            edges={edges}
            nodeTypes={nodeTypes}
            edgeTypes={edgeTypes}
            onNodesChange={onNodesChange}
            onEdgesChange={onEdgesChange}
            onConnect={onConnect}
            onNodesDelete={onNodesDelete}
            onEdgesDelete={onEdgesDelete}
            onNodeClick={onNodeClick}
            onPaneClick={onPaneClick}
            onInit={setRfInstance}
            fitView
          >
            <Background />
            <Controls />
          </ReactFlow>
        </EdgeLabelLayoutProvider>

        {selectedNode && (
          <IamNodeInspector
            apiClients={apiClients}
            projectId={projectId}
            node={selectedNode}
            roleBindings={roleBindingsByNodeId.get(selectedNode.id) ?? []}
            inheritedRoles={effectiveRolesByNodeId.get(selectedNode.id)?.inheritedRoles ?? []}
            onClose={() => setSelectedNodeId(null)}
            onRoleBindingsChanged={invalidateRoleBindings}
            onEntityDeleted={() => {
              invalidateEntities();
              invalidateRelationships();
              setSelectedNodeId(null);
            }}
          />
        )}
      </div>
    </div>
  );
}
