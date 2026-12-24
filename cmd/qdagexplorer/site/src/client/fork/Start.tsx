import { FormEvent } from "react";
import { Helmet } from "react-helmet-async";
import { useNavigate } from "react-router";
import { useAnswers } from "./answers";
import { Dag } from "./Dag";
import { OpenFork } from "./OpenFork";

const description = "Name your network, set its coin, and download everything needed to run it: node, wallet, miner and start scripts.";

/** What a fork is and what the visitor gets, before the questions. */
export const Start = () => {
  const { form, answer } = useAnswers();
  const navigate = useNavigate();
  const id = form.id || 'moonshot';
  const name = form.name.trim() || 'your fork';

  const start = (event: FormEvent) => {
    event.preventDefault();
    navigate('/create/name');
  };

  return (
    <>
      <Helmet>
        <title>Create a QuantumDAG fork</title>
        <meta name="description" content={description} />
        <meta property="og:title" content="Create a QuantumDAG fork" />
        <meta property="og:description" content={description} />
      </Helmet>
      <section className="hero">
        <h1>Start your own network from QuantumDAG</h1>
        <p className="lead">Answer a few questions and download a ready-made package: node, wallet, miner and start scripts, all set up for your coin.</p>
        {/* Works without JavaScript as far as it can: it leads to the form, which says what it needs. */}
        <form className="start" action="/create/name" onSubmit={start}>
          <label htmlFor="start-name">Name your network</label>
          <div className="start-row">
            <input id="start-name" maxLength={40} autoComplete="off" placeholder="Moonshot" value={form.name} onChange={(event) => answer('name', event.target.value)} />
            <button className="primary">Create a fork</button>
          </div>
        </form>
        <OpenFork />
      </section>
      <Dag name={form.name} done={0} />
      <main className="home">
        <section>
          <h2>What you download</h2>
          <p>One zip of about 50 MB for Windows, Linux or macOS. Everything in it already belongs to {name}, so there is nothing to install or compile.</p>
          <dl className="files">
            <div><dt>{id}-node</dt><dd>Runs the network and keeps its ledger</dd></div>
            <div><dt>{id}-wallet</dt><dd>Holds coins and sends payments</dd></div>
            <div><dt>{id}-miner</dt><dd>Mines with the processor</dd></div>
            <div><dt>{id}-stratum</dt><dd>Connects graphics cards and other miners</dd></div>
            <div><dt>{id}-seeder</dt><dd>Helps new nodes find the network</dd></div>
            <div><dt>{id}-ctl</dt><dd>Sends commands to the node</dd></div>
            <div><dt>start scripts</dt><dd>Start the node, the wallet and mining</dd></div>
            <div><dt>START-HERE.txt</dt><dd>A guide with your own names and ports</dd></div>
          </dl>
        </section>
        <section>
          <h2>From download to running network</h2>
          <ol className="plan">
            <li><h3>Start the first node</h3><p>Unpack the zip on a computer that can stay on, and run <b>start-first-node</b>.</p></li>
            <li><h3>Make a wallet and mine</h3><p>Run <b>start-wallet</b>, then <b>mine</b> with your new address. The first blocks appear within seconds.</p></li>
            <li><h3>Invite others</h3><p>Send them your fork's link. Everyone who opens it gets the same network, for their own system.</p></li>
          </ol>
        </section>
        <section>
          <h2>What you should know first</h2>
          <dl className="facts">
            <div><dt>It starts empty</dt><dd>Your fork has its own ledger. It does not copy anyone's QDAG balance, and its coins cannot be used on QuantumDAG.</dd></div>
            <div><dt>It needs a computer that stays on</dt><dd>At least one node has to run all the time, reachable from the internet, so others can join.</dd></div>
            <div><dt>A small network is easy to attack</dt><dd>It uses the same mining algorithm as QuantumDAG. Until enough people mine your coin, someone with more computing power can undo recent payments.</dd></div>
            <div><dt>Nothing you enter is stored here</dt><dd>Your answers are used to build the package and are not kept on the server.</dd></div>
          </dl>
        </section>
      </main>
    </>
  );
};
