import type { TRPCBuiltRouter, TRPCQueryProcedure, TRPCMutationProcedure, TRPCDefaultErrorShape } from "@trpc/server";
import type { ProcedureInputs } from "./inputs";
import type { ProcedureOutputs } from "./outputs";
import type { procedureKinds } from "./procedure-kinds";

type ProcedureRecord = {
  [R in keyof ProcedureInputs]: {
    [P in keyof ProcedureInputs[R]]: P extends keyof (typeof procedureKinds)[R]
      ? (typeof procedureKinds)[R][P] extends "useQuery"
        ? TRPCQueryProcedure<{ input: ProcedureInputs[R][P]; output: ProcedureOutputs[R][P]; meta: object }>
        : TRPCMutationProcedure<{ input: ProcedureInputs[R][P]; output: ProcedureOutputs[R][P]; meta: object }>
      : never;
  };
};
export type ClientRouter = TRPCBuiltRouter<{
  ctx: object; meta: object; transformer: true;
  errorShape: TRPCDefaultErrorShape & { data: TRPCDefaultErrorShape["data"] & { zodError?: { fieldErrors: Record<string, string[]> } } };
}, ProcedureRecord>;
export type { ProcedureInputs, ProcedureOutputs };
