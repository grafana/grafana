import { TextSandbox, type TextSandboxProps } from './TextSandbox';

interface Props {
  html: string;
  customCSS?: string;
  interactions?: TextSandboxProps['interactions'];
  className?: string;
  testId?: string;
  hasData?: boolean;
  minHeight?: number;
  consent?: TextSandboxProps['consent'];
}

/** Shared by the panel and the edit-time preview so they can't diverge. */
export function TextNGHtmlView({ hasData = false, ...props }: Props) {
  return <TextSandbox {...props} hasData={hasData} />;
}
