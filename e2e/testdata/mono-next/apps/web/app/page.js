import greet from "@mono/greeting";

export const dynamic = "force-dynamic";

export default function Page() {
  return <h1>{greet("next")}</h1>;
}
