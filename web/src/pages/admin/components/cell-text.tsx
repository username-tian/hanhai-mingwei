import { TruncatedText } from '@/components/truncated-text';

type CellTextProps = {
  value: string | undefined;
  /** What the hover reveals when it is not the value itself. */
  tooltip?: React.ReactNode;
  maxWidth: string;
  font?: string;
};

/**
 * A server-returned string in a table cell: truncated to `maxWidth` and
 * revealable on hover; empty values collapse to a placeholder.
 */
export function CellText({ value, tooltip, maxWidth, font }: CellTextProps) {
  if (!value) {
    return <span className="text-text-disabled">-</span>;
  }
  return (
    <TruncatedText
      as="span"
      className={`block truncate ${maxWidth} ${font ?? ''}`}
      tooltip={tooltip ?? value}
    >
      {value}
    </TruncatedText>
  );
}
