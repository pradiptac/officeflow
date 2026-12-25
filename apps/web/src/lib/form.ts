/**
 * Turns form fields into a request body: "name[]" becomes a list, a checkbox true or
 * false, a date the end of that day, and an empty field null.
 */
export function toBody(form: HTMLFormElement): Record<string, unknown> {
  const body: Record<string, unknown> = {};
  for (const field of form.elements) {
    if (!(field instanceof HTMLInputElement || field instanceof HTMLSelectElement) || !field.name || field.disabled) {
      continue;
    }
    const value = field.value.trim();
    if (field.name.endsWith("[]")) {
      const list = (body[field.name.slice(0, -2)] ??= []) as string[];
      if (!(field instanceof HTMLInputElement) || field.checked) {
        list.push(value);
      }
    } else if (field.type === "checkbox") {
      body[field.name] = (field as HTMLInputElement).checked;
    } else if (field.type === "date" && value) {
      body[field.name] = new Date(`${value}T23:59:59`).toISOString();
    } else {
      body[field.name] = value || null;
    }
  }
  return body;
}

/** Sends a change to the API and returns the problem as text, or null if it worked. */
export async function send(method: string, path: string, body?: unknown): Promise<string | null> {
  try {
    const response = await fetch(`/api/v1${path}`, {
      method,
      headers: body === undefined ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    if (response.ok) {
      return null;
    }
    if (response.status === 401) {
      return "You are signed out. Open the start page to sign in again.";
    }
    const answer = (await response.json()) as { error?: { message?: string } };
    return answer.error?.message ?? unknownProblem;
  } catch {
    return unknownProblem;
  }
}

const unknownProblem = "The server does not answer. Check your connection and try again.";
