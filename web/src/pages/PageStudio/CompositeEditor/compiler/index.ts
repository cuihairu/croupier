/** Compiler facade: the public entry for the tree <-> CompositeSection
 * bidirectional transforms. The implementation is split across four modules:
 * types (shared types/constants), normalize (parameter normalization),
 * compile (tree->sections), decompile (sections->tree); the exported surface
 * keeps the pre-split single-file shape (zero changes to caller and test
 * import paths). */
export { compileTree } from './compile';
export { decompileToTree } from './decompile';
export { SECTION_KEY_RE } from './types';
export type { CompiledSection, CompiledAction, CompileResult, SpecSectionLike } from './types';
