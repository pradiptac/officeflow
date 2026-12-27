const colours = ["violet", "blue", "teal", "orchid", "grey"] as const;

/** The same tag has the same colour on every page. Two tags can share one: the name tells them apart. */
export function tagColour(id: string) {
  let sum = 0;
  for (const letter of id) {
    sum = (sum * 31 + letter.charCodeAt(0)) % 9973;
  }
  return colours[sum % colours.length];
}
