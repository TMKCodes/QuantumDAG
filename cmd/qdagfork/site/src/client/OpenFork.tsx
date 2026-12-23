import { ChangeEvent, useRef, useState } from "react";
import { useNavigate } from "react-router";
import { forkPath, openFork } from "./fork";

/** Opens the qdag-network.json of a fork that was made earlier. */
export function OpenFork() {
  const input = useRef<HTMLInputElement>(null);
  const [error, setError] = useState('');
  const navigate = useNavigate();

  const open = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    setError('');
    if (!file) return;
    try {
      if (file.size > 60000) throw new Error('This is not a qdag-network.json file.');
      const { problems, definition } = await openFork(await file.text());
      if (problems.length > 0) throw new Error(`This file is not valid. ${problems[0].message}`);
      navigate(forkPath(definition));
    } catch (problem) {
      setError((problem as Error).message);
    }
    if (input.current) input.current.value = '';
  };

  return (
    <>
      <p className="open-fork">
        Already have a fork?{' '}
        <button type="button" className="link" onClick={() => input.current?.click()}>Open its qdag-network.json</button>
        <input ref={input} type="file" accept=".json,application/json" hidden onChange={open} />
      </p>
      <p className="error" role="alert">{error}</p>
    </>
  );
}
