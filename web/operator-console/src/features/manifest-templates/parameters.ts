import { ParameterType, type TemplateParameter } from "@minerva/api-client";

const types: Record<string, ParameterType> = {
  string: ParameterType.STRING,
  integer: ParameterType.INTEGER,
  boolean: ParameterType.BOOLEAN,
};

export interface ParsedParameter {
  name: string;
  type: ParameterType;
  defaultValue?: string;
}

/**
 * Reads one `name[:type][=default]` per line, as `minerva-operator templates --param` does.
 * badLine is the first line whose type is unknown, 0 when there is none.
 */
export function parseParameters(text: string): { parameters: ParsedParameter[]; badLine: number } {
  const parameters: ParsedParameter[] = [];
  const lines = text.split("\n");
  for (const [index, line] of lines.entries()) {
    if (line.trim() === "") continue;
    const equals = line.indexOf("=");
    const declaration = equals < 0 ? line : line.slice(0, equals);
    const [name = "", kind = "string"] = declaration.split(":");
    const type = types[kind.trim()];
    if (type === undefined) return { parameters: [], badLine: index + 1 };
    parameters.push({ name: name.trim(), type, ...(equals < 0 ? {} : { defaultValue: line.slice(equals + 1) }) });
  }
  return { parameters, badLine: 0 };
}

/** The reverse of parseParameters. Descriptions have no place in the line form and are not kept. */
export function formatParameters(parameters: readonly TemplateParameter[]): string {
  return parameters
    .map((p) => {
      const kind = Object.keys(types).find((key) => types[key] === p.type) ?? "string";
      return `${p.name}:${kind}${p.defaultValue === undefined ? "" : `=${p.defaultValue}`}`;
    })
    .join("\n");
}
