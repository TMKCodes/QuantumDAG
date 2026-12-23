import { Helmet } from "react-helmet-async";
import { Link } from "react-router";

export const NotFound = () => (
  <main className="message">
    <Helmet><title>Page not found</title></Helmet>
    <h1>There is no page here</h1>
    <p><Link to="/">Create a fork</Link></p>
  </main>
);
