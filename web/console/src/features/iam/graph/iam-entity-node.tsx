import { useTranslation } from "@minerva/i18n";
import { Badge } from "@minerva/ui";
import { Handle, type NodeProps, Position } from "@xyflow/react";
import React from "react";
import { type EntityKind, entityKindKey, type GraphNode } from "./graph-model";

// Distinguishes node kind by color (in addition to the text label) so the
// shape of a group's hierarchy reads at a glance. Colors are theme-aware
// custom properties defined in iam-graph.css.
const KIND_CLASS_NAME: Record<EntityKind, string> = {
  user: "iam-entity-node--user",
  "service-account": "iam-entity-node--service-account",
  group: "iam-entity-node--group",
};

// A node shows its own roles plus a de-duplicated summary of roles inherited
// via group membership, capped so a heavily-permissioned entity doesn't
// balloon the canvas. The full breakdown (including which group an inherited
// role came from) is available in the node inspector.
const MAX_VISIBLE_ROLE_BADGES = 4;

export function IamEntityNode({ data }: NodeProps<GraphNode>): React.ReactElement {
  const { t } = useTranslation();
  const ownRoles = data.roleNames.map((name) => ({ name, inherited: false as const }));
  const inheritedRoles = data.inheritedRoleNames
    .filter((name) => !data.roleNames.includes(name))
    .map((name) => ({ name, inherited: true as const }));
  const allRoles = [...ownRoles, ...inheritedRoles];
  const visibleRoles = allRoles.slice(0, MAX_VISIBLE_ROLE_BADGES);
  const hiddenCount = allRoles.length - visibleRoles.length;

  return (
    <div className={`iam-entity-node rounded border px-3 py-2 shadow-sm ${KIND_CLASS_NAME[data.kind]}`}>
      <Handle type="target" position={Position.Left} />
      <Badge variant="outline" className="mb-1 block w-fit iam-entity-node__kind-badge">
        {t(`graph.kind.${entityKindKey(data.kind)}`)}
      </Badge>
      <div className="text-sm font-medium">{data.label}</div>
      <div className="mt-1 flex max-w-[220px] flex-wrap items-center gap-1">
        {allRoles.length > 0 ? (
          <>
            {visibleRoles.map((role) => (
              <Badge
                key={`${role.inherited ? "inherited" : "own"}:${role.name}`}
                variant="secondary"
                className={`text-[10px] ${role.inherited ? "iam-role-badge--inherited" : ""}`}
                title={role.inherited ? t("graph.inheritedFrom", { name: role.name }) : role.name}
              >
                {role.name}
              </Badge>
            ))}
            {hiddenCount > 0 && (
              <Badge variant="outline" className="text-[10px]" title={t("graph.moreRoles", { count: hiddenCount })}>
                +{hiddenCount}
              </Badge>
            )}
          </>
        ) : (
          <span className="text-[10px] text-muted-foreground">{t("graph.noRoles")}</span>
        )}
      </div>
      <Handle type="source" position={Position.Right} />
    </div>
  );
}
