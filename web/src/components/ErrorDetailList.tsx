/** Structured error detail list: renders the details of the unified backend error body (field path to failure reason).
 *
 * Shared by preview/save/publish rejections, presenting the reasons inline item by item,
 * distinct from the older shape that showed a single vague message (the details face of the API Response Contract).
 */
import { extractErrorDetails } from '@/utils/errors';

export default function ErrorDetailList({ error }: { error: unknown }) {
  const details = extractErrorDetails(error);
  if (details.length === 0) return null;
  return (
    <ul style={{ margin: 0, paddingLeft: 18, maxHeight: 260, overflowY: 'auto' }}>
      {details.map((d, i) => (
        <li key={`${d.field}-${i}`}>
          {d.field ? (
            <>
              <code>{d.field}</code>
              {': '}
            </>
          ) : null}
          {d.message}
        </li>
      ))}
    </ul>
  );
}
