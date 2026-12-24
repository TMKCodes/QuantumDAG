import { renderToString } from "react-dom/server";
import { HelmetProvider } from "react-helmet-async";
import { StaticRouter, useLocation } from "react-router";
import { AnswersProvider } from "../client/fork/answers";
import { ForkPages } from "../client/fork/ForkPages";
import { complete, definitionFrom, firstStepWithProblem, forkPath, isForkPage, steps, toRequest } from "../client/fork/fork";

const Pages = () => <AnswersProvider><ForkPages location={useLocation()} /></AnswersProvider>;
const page = (path: string) => renderToString(
  <HelmetProvider context={{}}><StaticRouter location={path}><Pages /></StaticRouter></HelmetProvider>);

it('knows its pages', () => {
  expect(['/create', '/create/', '/create/check', '/fork'].every(isForkPage)).toBe(true);
  expect(['/', '/create/no', '/create/name/x', '/fork/x', '/blocks'].some(isForkPage)).toBe(false);
});

describe('the form', () => {
  it.each(steps)('has an input and a place for the problem of every field in $name', ({ name, fields }) => {
    const html = page(`/create/${name}`);
    for (const field of fields) {
      expect(html).toContain(`id="${field}"`);
      expect(html).toContain(`id="${field}-error"`);
    }
  });

  it('suggests what follows from the name, and keeps what was entered', () => {
    expect(complete({ name: '2 Möon Shot 7' })).toMatchObject({ id: 'moonshot7', ticker: 'MOON', addressPrefix: 'moonshot' });
    expect(complete({ name: 'Moon Shot', ticker: 'SHOT' })).toMatchObject({ id: 'moonshot', ticker: 'SHOT' });
    expect(complete({ name: 'Moon Shot', ticker: '' }).ticker).toBe('');
  });

  it('suggests ports that depend on the short name and stay in range', () => {
    const form = complete({ name: 'Moonshot' });
    expect(Number(form.p2pPort)).toBe(Number(form.rpcPort) + 1);
    expect(Number(form.rpcPort)).toBeGreaterThanOrEqual(20000);
    expect(Number(form.p2pPort)).toBeLessThan(32768);
    expect(complete({ name: 'Moonshot', id: 'other' }).rpcPort).not.toBe(form.rpcPort);
  });

  it('sends texts for amounts and never an unset start time as now', () => {
    const request = toRequest(complete({ name: 'Moon', blockReward: '0,25', seedNodes: ' a.example\n b.example, ', when: 'later' }));
    expect(request).toMatchObject({ blockReward: '0.25', seedNodes: ['a.example', 'b.example'], startTime: 1 });
    expect(toRequest(complete({ genesisTimestamp: '2030-01-01T00:00' })).startTime).toBe(0);
  });

  it('finds the first step with a problem, up to the current one', () => {
    const problems = [{ field: 'p2pPort', message: '' }, { field: 'blockReward', message: '' }];
    expect(firstStepWithProblem(problems, 3)).toBe(1);
    expect(firstStepWithProblem(problems, 0)).toBe(-1);
  });
});

describe('the link of a fork', () => {
  it('holds the network file unchanged', () => {
    const definition = '{\n  "name": "Möon 🚀 <b>??>>",\n  "blockReward": 1709999999999999999\n}\n';
    const path = forkPath(definition);
    expect(path).toMatch(/^\/fork#[A-Za-z0-9_-]+$/);
    expect(definitionFrom(path.slice('/fork'.length))).toBe(definition);
  });

  it.each(['', '#', '#%%%', '#_w'])('refuses %p', (hash) => expect(definitionFrom(hash)).toBeNull());
});
