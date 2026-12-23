import { Link, Route, Routes, useLocation } from "react-router";
import { AnswersProvider } from "./answers";
import { Create } from "./routes/Create";
import { ForkPage } from "./routes/ForkPage";
import { Home } from "./routes/Home";
import { NotFound } from "./routes/NotFound";

export default function App() {
  const { pathname } = useLocation();
  return (
    <AnswersProvider>
      {pathname !== '/' && <p className="site-name"><Link to="/">Create a QuantumDAG fork</Link></p>}
      <Routes>
        <Route path="/" element={<Home />} />
        <Route path="/create/:step" element={<Create />} />
        <Route path="/fork" element={<ForkPage />} />
        <Route path="*" element={<NotFound />} />
      </Routes>
    </AnswersProvider>
  );
}
