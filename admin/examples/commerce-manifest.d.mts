import type { BackendManifest, ExtensionManifest } from "pressprout-admin/sdk";
export declare const aggregate: string;
export declare const command: string;
export declare const publishCommand: string;
export declare const withdrawCommand: string;
export declare const purgeCommand: string;
export declare const viewID: string;
export declare const widgetID: string;
export declare function commerceManifest(backend: BackendManifest): ExtensionManifest;

export const quoteAggregate: "commerce.catalog.quotes";
export const createQuoteCommand: "commerce.catalog.create-quote";
export const quoteViewID: "commerce.catalog.quote-inspector";

export const orderAggregate: "commerce.catalog.orders";
export const createOrderCommand: "commerce.catalog.create-order";
export const orderViewID: "commerce.catalog.order-inspector";
