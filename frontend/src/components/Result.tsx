import type { Classification, Level } from '../api'

const levelCopy: Record<Level, string> = {
  public: 'Fine to share with anyone.',
  internal: 'For people in your organization.',
  confidential: 'For people cleared for confidential data.',
  restricted: 'For people cleared for restricted data.',
}

const kindLabel: Record<string, string> = {
  private_key: 'Private keys',
  aws_access_key: 'AWS access keys',
  credit_card: 'Payment card numbers',
  cbu: 'Bank account numbers (CBU)',
  cuit_cuil: 'Tax IDs (CUIT/CUIL)',
  dni: 'National ID numbers (DNI)',
  email: 'Email addresses',
  confidential_marking: 'Confidentiality markings',
}

function sourceLabel(source: string): string {
  if (source === 'rules') return 'pattern rules'
  const provider = source.split('llm:')[1]
  return provider ? `pattern rules and ${provider}` : source
}

export function Result({ fileName, result }: { fileName: string; result: Classification }) {
  // The classifier's verdict; the policy picker below it can raise it.
  return (
    <article className="result" aria-label={`Classification of ${fileName}`}>
      <header className="result-head">
        <p className="result-file">{fileName}</p>
        <div className="result-level">
          <span className={`level level-${result.level}`}>{result.level}</span>
          <span className="result-level-copy">{levelCopy[result.level]}</span>
        </div>
      </header>

      <dl className="result-grid">
        <div>
          <dt>Why</dt>
          <dd>{result.reason}</dd>
        </div>
        <div>
          <dt>Checked with</dt>
          <dd>{sourceLabel(result.source)}</dd>
        </div>
        {result.categories.length > 0 && (
          <div>
            <dt>Categories</dt>
            <dd className="tags">
              {result.categories.map((c) => (
                <span key={c} className="tag">
                  {c.replace('_', ' ')}
                </span>
              ))}
            </dd>
          </div>
        )}
      </dl>

      {result.findings.length > 0 && (
        <table className="findings">
          <caption>What the rules found</caption>
          <thead>
            <tr>
              <th scope="col">Data</th>
              <th scope="col" className="num">
                Matches
              </th>
            </tr>
          </thead>
          <tbody>
            {result.findings.map((f) => (
              <tr key={f.kind}>
                <td>{kindLabel[f.kind] ?? f.kind}</td>
                <td className="num">{f.count}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      <p className="result-foot">
        Only the kind and number of matches are reported. The values themselves never leave the classifier.
      </p>
    </article>
  )
}
