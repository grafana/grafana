export interface ComponentStory {
  id: string;
  name: string;
  snippet: string;
}

export interface ComponentManifestEntry {
  id: string;
  name: string;
  path: string;
  import?: string;
  description?: string;
  jsDocTags?: Record<string, string[]>;
  stories: ComponentStory[];
  reactDocgenTypescript?: {
    description?: string;
    displayName?: string;
    tags?: Record<string, string>;
    props?: Record<string, DocgenProp>;
  };
  error?: { name: string; message: string };
}

export interface DocgenProp {
  name: string;
  description?: string;
  required?: boolean;
  defaultValue?: { value: string } | null;
  type?: { name: string; raw?: string; value?: Array<{ value: string }> };
}

export interface ComponentsManifest {
  components: Record<string, ComponentManifestEntry>;
}

export interface DocsManifestEntry {
  id: string;
  name: string;
  path: string;
  title: string;
  content: string;
  summary?: string;
}

export interface DocsManifest {
  docs: Record<string, DocsManifestEntry>;
}

export interface StoryIndexEntry {
  id: string;
  title: string;
  type: string;
}

export interface StoryIndex {
  entries: Record<string, StoryIndexEntry>;
}
