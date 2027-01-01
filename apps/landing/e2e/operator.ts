// SPDX-License-Identifier: Elastic-2.0

// Made-up values for the variables of build/landing/static-server.yaml that the imprint and the
// privacy page read. Every variable has a value, so the test server only replaces text and removes no
// element. `task check:image-run` tests the pages with empty values on the real file server.
const values: Record<string, string> = {
  operator_name: 'Erika Beispiel',
  operator_street: 'Beispielweg 1',
  operator_postal_code: '12345',
  operator_city: 'Beispielstadt',
  operator_email: 'mail@example.com',
  operator_country: 'Germany',
  operator_phone: '+49 30 000000',
  operator_representative: 'Max Beispiel',
  operator_register: 'HRB 0000 Beispielstadt',
  operator_vat_id: 'DE000000000',
  operator_content_responsible: 'Mia Beispiel',
  operator_data_protection: 'privacy@example.com',
  privacy_self_hosting: 'true',
  privacy_hetzner_hosting: 'true',
  privacy_cloudflare: 'true',
}

/** Writes the values into a file of the build. A variable without a value is an error. */
export function fillOperator(text: string): string {
  return text.replace(/https:(?:\/\/|\\u002F\\u002F)__ss_(\w+?)__\.invalid/g, (_, name: string) => {
    const value = values[name]
    if (value === undefined) throw new Error(`the test server has no value for ${name}`)
    return value
  })
}
