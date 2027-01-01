import * as React from "react";
import { Badge } from "../components/badge";
import { Button } from "../components/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "../components/card";
import { CodeBlock } from "../components/code-block";
import { CommandPalette, useCommandPaletteShortcut } from "../components/command-palette";
import { ConfirmDialog } from "../components/confirm-dialog";
import { DataTable } from "../components/data-table";
import { DropdownMenuItem } from "../components/dropdown-menu";
import { EmptyState } from "../components/empty-state";
import { FormDialog } from "../components/form-dialog";
import { FormField } from "../components/form-field";
import { IdCell } from "../components/id-cell";
import { Input } from "../components/input";
import { PageHeader } from "../components/page-header";
import { RowActions } from "../components/row-actions";
import { Select } from "../components/select";
import { Skeleton } from "../components/skeleton";
import { StatusBadge } from "../components/status-badge";
import { Switch } from "../components/switch";
import { TableLink } from "../components/table-link";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/tabs";
import { TimeCell } from "../components/time-cell";
import { ToastProvider, useToast } from "../components/toast";
import { Tooltip } from "../components/tooltip";
import { ThemeSwitcher } from "../theme/theme-switcher";

interface DemoRow {
  id: string;
  name: string;
  status: string;
  replicas: number;
}

const ROWS: DemoRow[] = [
  { id: "1", name: "web", status: "Ready", replicas: 3 },
  { id: "2", name: "api", status: "Building", replicas: 2 },
  { id: "3", name: "worker", status: "Failed", replicas: 0 },
];

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="flex flex-col gap-3 border-t border-border pt-6">
      <h2 className="text-lg font-semibold">{title}</h2>
      {children}
    </section>
  );
}

function SwitchDemo() {
  const [checked, setChecked] = React.useState(false);
  return (
    <div className="flex items-center gap-3">
      <Switch aria-label="Auto-activate" checked={checked} onCheckedChange={setChecked} />
      <span className="text-sm">{checked ? "On" : "Off"} (applies immediately)</span>
    </div>
  );
}

function ToastDemo() {
  const { toast } = useToast();
  return (
    <div className="flex gap-2">
      <Button variant="outline" onClick={() => toast({ title: "Saved", description: "Settings were updated." })}>
        Show toast
      </Button>
      <Button
        variant="outline"
        onClick={() => toast({ title: "Failed", description: "Try again.", variant: "destructive" })}
      >
        Show error toast
      </Button>
    </div>
  );
}

// Dev-only living reference for @minerva/ui. Plain English strings on purpose:
// it documents components, it is not a product screen.
function UiCatalog() {
  const [confirmOpen, setConfirmOpen] = React.useState(false);
  const [paletteOpen, setPaletteOpen] = React.useState(false);
  const [formOpen, setFormOpen] = React.useState(false);
  useCommandPaletteShortcut(setPaletteOpen);

  return (
    <ToastProvider closeLabel="Close">
      <main className="mx-auto flex max-w-4xl flex-col gap-8 p-6">
        <PageHeader
          title="UI catalog"
          description="Every shared component in light and dark."
          actions={
            <ThemeSwitcher
              labels={{ label: "Theme", light: "Light", dark: "Dark", system: "System" }}
              className="w-36"
            />
          }
        />

        <Section title="Buttons">
          <div className="flex flex-wrap gap-2">
            <Button>Default</Button>
            <Button variant="secondary">Secondary</Button>
            <Button variant="outline">Outline</Button>
            <Button variant="ghost">Ghost</Button>
            <Button variant="destructive">Destructive</Button>
            <Button variant="link">Link</Button>
            <Button disabled>Disabled</Button>
            <Tooltip content="Tooltip on focus or hover">
              <Button variant="outline">With tooltip</Button>
            </Tooltip>
          </div>
        </Section>

        <Section title="Badges and status">
          <div className="flex flex-wrap gap-2">
            <Badge>Default</Badge>
            <Badge variant="secondary">Secondary</Badge>
            <Badge variant="outline">Outline</Badge>
            <Badge variant="destructive">Destructive</Badge>
          </div>
          <div className="flex flex-wrap gap-2">
            <StatusBadge status="Ready" />
            <StatusBadge status="Building" />
            <StatusBadge status="Pending" />
            <StatusBadge status="Failed" />
            <StatusBadge status="Suspended" />
            <StatusBadge status="Degraded" />
            <StatusBadge status="Deleting" />
          </div>
        </Section>

        <Section title="Form">
          <div className="grid max-w-sm gap-4">
            <FormField label="Name" hint="Lowercase letters and dashes." required>
              {(props) => <Input {...props} placeholder="my-app" />}
            </FormField>
            <FormField label="Region" error="Region is required.">
              {(props) => <Input {...props} />}
            </FormField>
          </div>
        </Section>

        <Section title="Table cells">
          <p className="text-sm text-muted-foreground">
            Name link as the primary action, a row-end menu for the rest, a short ID with copy, and a relative time with
            the absolute time on hover.
          </p>
          <div className="flex flex-wrap items-center gap-6">
            <TableLink href="#web">web</TableLink>
            <IdCell id="7c9e6679-7425-40de-944b-e07fc1f90ae7" copyLabel="Copy ID" copiedLabel="Copied" />
            <TimeCell value="2026-11-18T09:00:00Z" relative="3 minutes ago" absolute="Nov 18, 2026, 18:00 JST" />
            <Button size="xs" variant="outline">
              Compact
            </Button>
            <RowActions label="Actions for web">
              <DropdownMenuItem>Rename</DropdownMenuItem>
              <DropdownMenuItem destructive>Delete</DropdownMenuItem>
            </RowActions>
          </div>
        </Section>

        <Section title="Form dialog">
          <div>
            <Button variant="outline" onClick={() => setFormOpen(true)}>
              Open form dialog
            </Button>
          </div>
          <FormDialog
            open={formOpen}
            onOpenChange={setFormOpen}
            title="Create application"
            description="Name it for the service it runs."
            error="Name already exists."
            onSubmit={() => setFormOpen(false)}
            submitLabel="Create"
            cancelLabel="Cancel"
            closeLabel="Close"
          >
            <FormField label="Name" required>
              {(props) => <Input {...props} />}
            </FormField>
          </FormDialog>
        </Section>

        <Section title="Switch">
          <SwitchDemo />
        </Section>

        <Section title="Select">
          <div className="max-w-xs">
            <Select
              aria-label="Environment"
              placeholder="Choose an environment"
              onValueChange={() => {}}
              options={[
                { value: "dev", label: "Development" },
                { value: "prod", label: "Production" },
              ]}
            />
          </div>
        </Section>

        <Section title="Tabs">
          <Tabs defaultValue="overview">
            <TabsList aria-label="Demo sections">
              <TabsTrigger value="overview">Overview</TabsTrigger>
              <TabsTrigger value="logs">Logs</TabsTrigger>
            </TabsList>
            <TabsContent value="overview">Overview content</TabsContent>
            <TabsContent value="logs">Logs content</TabsContent>
          </Tabs>
        </Section>

        <Section title="Card">
          <Card>
            <CardHeader>
              <CardTitle>Requests</CardTitle>
              <CardDescription>Last 24 hours</CardDescription>
            </CardHeader>
            <CardContent>12,480</CardContent>
          </Card>
        </Section>

        <Section title="Data table">
          <DataTable
            columns={[
              { id: "name", header: "Name", cell: (r: DemoRow) => r.name, sortValue: (r) => r.name },
              { id: "status", header: "Status", cell: (r) => <StatusBadge status={r.status} /> },
              { id: "replicas", header: "Replicas", cell: (r) => r.replicas, sortValue: (r) => r.replicas },
            ]}
            data={ROWS}
            getRowId={(r) => r.id}
            filterText={(r) => r.name}
            labels={{
              filter: "Filter applications",
              noResults: "No matching applications",
              previous: "Previous page",
              next: "Next page",
              pageOf: (page, total) => `Page ${page} of ${total}`,
            }}
          />
        </Section>

        <Section title="Empty state">
          <EmptyState
            title="No applications yet"
            description="Deploy your first application to see it here."
            action={<Button>Create application</Button>}
          />
        </Section>

        <Section title="Skeleton">
          <div className="grid gap-2" aria-busy="true">
            <Skeleton className="h-4 w-1/2" />
            <Skeleton className="h-4 w-3/4" />
          </div>
        </Section>

        <Section title="Code block">
          <CodeBlock code="minerva apps deploy --env production" />
        </Section>

        <Section title="Dialogs">
          <div>
            <Button variant="destructive" onClick={() => setConfirmOpen(true)}>
              Delete application
            </Button>
            <ConfirmDialog
              open={confirmOpen}
              onOpenChange={setConfirmOpen}
              title="Delete application"
              description="This permanently deletes the application and its releases."
              confirmText="my-app"
              typeToConfirmLabel="Type my-app to confirm"
              confirmLabel="Delete"
              cancelLabel="Cancel"
              onConfirm={() => setConfirmOpen(false)}
            />
          </div>
        </Section>

        <Section title="Toast">
          <ToastDemo />
        </Section>

        <Section title="Command palette">
          <Button variant="outline" onClick={() => setPaletteOpen(true)}>
            Open (⌘K / Ctrl+K)
          </Button>
          <CommandPalette
            open={paletteOpen}
            onOpenChange={setPaletteOpen}
            title="Command palette"
            placeholder="Type a command or search..."
            emptyLabel="No results"
            items={[
              { id: "apps", label: "Applications", group: "Compute", onSelect: () => {} },
              { id: "buckets", label: "Buckets", group: "Data", onSelect: () => {} },
            ]}
          />
        </Section>
      </main>
    </ToastProvider>
  );
}

export { UiCatalog };
