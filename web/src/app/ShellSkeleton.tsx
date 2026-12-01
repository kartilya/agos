/** The shape of the app while Agos finds out whether you are signed in. */
export function ShellSkeleton() {
  return (
    <div className="app" aria-busy="true" role="status" aria-label="Loading Agos">
      <div className="rail" aria-hidden="true">
        <div className="logo" />
        {[0, 1, 2, 3].map((i) => (
          <span key={i} className="sk-nav" />
        ))}
      </div>
      <div className="col" aria-hidden="true">
        <div className="top">
          <div className="sk-head">
            <span className="sk-line" style={{ width: 120, height: 20 }} />
            <span className="sk-line" style={{ width: 200 }} />
          </div>
        </div>
        <main>
          <span className="sk-block" />
        </main>
      </div>
    </div>
  )
}
