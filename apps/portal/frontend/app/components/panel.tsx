import type { ReactNode } from "react";

/** The white card of the state screens: a picture in a soft circle, a title, a sentence and actions. */
export function Panel({ art, title, children, actions }: { art: string; title: ReactNode; children?: ReactNode; actions?: ReactNode }) {
  return (
    <section className="mx-auto mt-24 flex max-w-500 flex-col items-center rounded-xl bg-surface px-24 py-40 text-center md:mt-56 md:px-48 md:py-48">
      <img src={art} alt="" width={160} height={160} />
      <h1 className="mt-24 text-section">{title}</h1>
      {children && <p className="mt-8 max-w-420 text-body text-muted">{children}</p>}
      {actions && <div className="mt-20 flex flex-wrap justify-center gap-10">{actions}</div>}
    </section>
  );
}
