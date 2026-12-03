// FE-5: user-visible text in Svelte markup must come from the i18n catalogue.
// Flags text nodes and the text-bearing attributes (alt, title, placeholder,
// aria-label) that contain a literal letter. Punctuation and whitespace are allowed.

const LETTER = /\p{L}/u;
const TEXT_ATTRS = new Set(['alt', 'title', 'placeholder', 'aria-label', 'aria-description']);

function insideRawElement(node) {
  for (let p = node.parent; p; p = p.parent) {
    if (p.type === 'SvelteStyleElement' || p.type === 'SvelteScriptElement') return true;
  }
  return false;
}

/** @type {import('eslint').Rule.RuleModule} */
export default {
  meta: {
    type: 'problem',
    docs: { description: 'disallow literal user-visible text in Svelte markup (use t())' },
    messages: {
      literal: 'Literal text "{{text}}": move it to the i18n catalogue and use t() (FE-5).',
    },
    schema: [],
  },
  create(context) {
    const report = (node, text) =>
      context.report({ node, messageId: 'literal', data: { text: text.trim().slice(0, 40) } });
    return {
      SvelteText(node) {
        if (LETTER.test(node.value) && !insideRawElement(node)) report(node, node.value);
      },
      SvelteAttribute(node) {
        if (!TEXT_ATTRS.has(node.key.name)) return;
        for (const v of node.value) {
          if (v.type === 'SvelteLiteral' && LETTER.test(v.value)) report(v, v.value);
        }
      },
    };
  },
};
