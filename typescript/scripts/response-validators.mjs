// Compile the two browser-facing response schemas ahead of time for the local client's CSP.
import { readFile, writeFile } from "node:fs/promises";
import Ajv2020 from "ajv/dist/2020.js";
import standaloneCode from "ajv/dist/standalone/index.js";

const text = await readFile(new URL("../../api/openapi/gb-v1.yaml", import.meta.url), "utf8");
const { components } = JSON.parse(text, (key, value) => key === "$ref"
  ? value.replace("#/components/schemas/", "#/$defs/") : value);
const ajv = new Ajv2020({ code: { source: true, esm: true } });
const id = "urn:gb:enrollment";
ajv.addSchema({ $id: id, $defs: components.schemas });
const validators = { isOptions: "Options", isCostResponse: "CostResponse" };
let declarations = 'import type { components } from "./contract";\n';
for (const [fn, schema] of Object.entries(validators)) {
  ajv.addSchema({ $ref: id + "#/$defs/" + schema }, schema);
  declarations += `export function ${fn}(value: unknown): value is components["schemas"]["${schema}"];\n`;
}
const output = new URL("../racegen/", import.meta.url);
await writeFile(new URL("validators.js", output), standaloneCode(ajv, validators));
await writeFile(new URL("validators.d.ts", output), declarations);
