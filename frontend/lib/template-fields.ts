import type { TemplateField } from "~/lib/api/types/data-contracts";

const NIL_TEMPLATE_FIELD_ID = "00000000-0000-0000-0000-000000000000";

/**
 * Go's zero `time.Time` in RFC 3339. `TemplateField.timeValue` is a required
 * `time.Time` on the backend, which rejects an empty string, so a newly added
 * text field has to carry this placeholder.
 */
export const EMPTY_TEMPLATE_FIELD_TIME = "0001-01-01T00:00:00Z";

/** Builds a template field with every value the backend contract requires. */
export function newTemplateField(overrides: Partial<TemplateField> = {}): TemplateField {
  return {
    id: NIL_TEMPLATE_FIELD_ID,
    name: "",
    type: "text",
    textValue: "",
    numberValue: 0,
    booleanValue: false,
    timeValue: EMPTY_TEMPLATE_FIELD_TIME,
    ...overrides,
  };
}
