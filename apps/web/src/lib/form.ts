/**
 * Turns form fields into a request body: "name[]" becomes a list of what is chosen, a checkbox true or
 * false, a date the end of that day, and an empty field null. data-as="day" keeps the date
 * as it is. With data-as="text" an empty
 * field stays an empty text, which clears the old one; data-as="number" makes a number or null, and
 * data-as="lines" a list of all lines with something in them.
 */
export function toBody(form: HTMLFormElement): Record<string, unknown> {
  const body: Record<string, unknown> = {};
  for (const field of form.elements) {
    if (!(field instanceof HTMLInputElement || field instanceof HTMLSelectElement || field instanceof HTMLTextAreaElement) || !field.name || field.disabled) {
      continue;
    }
    const value = field.value.trim();
    if (field.name.endsWith("[]")) {
      const list = (body[field.name.slice(0, -2)] ??= []) as string[];
      if (value && (!(field instanceof HTMLInputElement) || field.checked)) {
        list.push(value);
      }
    } else if (field.type === "checkbox") {
      body[field.name] = (field as HTMLInputElement).checked;
    } else if (field.type === "date" && value && field.dataset.as !== "day") {
      body[field.name] = new Date(`${value}T23:59:59`).toISOString();
    } else if (field.dataset.as === "lines") {
      body[field.name] = lines(value);
    } else if (field.dataset.as === "number") {
      body[field.name] = value === "" ? null : Number(value);
    } else {
      body[field.name] = value || (field.dataset.as === "text" ? "" : null);
    }
  }
  return body;
}

export const lines = (text: string) => text.split("\n").map((line) => line.trim()).filter(Boolean);

export type Answer<T> = { data: T; problem?: undefined; code?: undefined } | { data?: undefined; problem: string; code?: string };

/** Sends a request to the API. Never throws: a problem comes back as text for people. */
export async function call<T>(method: string, path: string, body?: unknown, headers: Record<string, string> = {}): Promise<Answer<T>> {
  try {
    const response = await fetch(`/api/v1${path}`, {
      method,
      headers: body === undefined ? headers : { "Content-Type": "application/json", ...headers },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    return understand<T>(response.status, await response.text());
  } catch {
    return { problem: unknownProblem };
  }
}

/** Turns an answer of the API into data or a problem. */
export function understand<T>(status: number, text: string): Answer<T> {
  if (status === 401) {
    return { problem: "You are signed out. Open the start page to sign in again.", code: "NOT_LOGGED_IN" };
  }
  try {
    const answer: unknown = text ? JSON.parse(text) : null;
    if (status >= 200 && status < 300) {
      return { data: answer as T };
    }
    const { error } = (answer ?? {}) as { error?: { code?: string; message?: string } };
    return { problem: error?.message ?? unknownProblem, code: error?.code };
  } catch {
    return { problem: unknownProblem };
  }
}

/** Sends a change to the API and returns the problem as text, or null if it worked. */
export async function send(method: string, path: string, body?: unknown): Promise<string | null> {
  return (await call(method, path, body)).problem ?? null;
}

export const unknownProblem = "The server does not answer. Check your connection and try again.";
